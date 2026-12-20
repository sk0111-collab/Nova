import { check } from 'k6';
import { Counter } from 'k6/metrics';
import { WebSocket } from 'k6/websockets';
import { parseRows, socketHeaders, socketURL } from './config.js';

// ws.jsonl is produced by apps/api/cmd/loadseed, which pre-provisions one
// single-use Redis ticket per device. This isolates the 10k WebSocket target
// from ticket-issuance throughput on small load generators.
const rows = parseRows(open('../../data/load/ws.jsonl'));
const socketsTotal = Number(__ENV.WS_SOCKETS || 10000);
const socketsPerVU = Number(__ENV.WS_PER_VU || 50);
const targetVUs = Math.ceil(socketsTotal / socketsPerVU);
// A 10k run can be split across several k6 processes on small generators.
// Each process owns a disjoint slice of the seeded ticket rows.
const rowOffset = Number(__ENV.WS_ROW_OFFSET || 0);
if (rowOffset < 0 || rowOffset + socketsTotal > rows.length) {
  throw new Error(
    `WS_ROW_OFFSET=${rowOffset} + WS_SOCKETS=${socketsTotal} exceeds seeded rows (${rows.length})`,
  );
}
// Absolute safety deadline: the server closes idle sockets at 60s. A slow
// event loop must never let sockets drift into that heartbeat window.
const closeDeadlineMs = Number(__ENV.WS_CLOSE_DEADLINE_MS || 58000);
// Keep every socket open briefly after its VU has completed, then close.
const holdSeconds = Number(__ENV.WS_HOLD_SECONDS || 5);
// Open sockets on a fixed per-VU cadence instead of waiting for each hello.
// Serializing on hello lets one slow handshake stall the rest of the VU, which
// undercounts opens even when the server is healthy.
const ticketIntervalMs = Number(__ENV.WS_TICKET_INTERVAL_MS || 250);
// The server closes a socket after 60s without any inbound frame. Ping well
// inside that window with a per-socket offset so 10k heartbeats never arrive
// as one burst and a busy JS event loop cannot trip the heartbeat timeout.
const pingIntervalMs = Number(__ENV.WS_PING_INTERVAL_MS || 20000);
// A single late heartbeat keeps long socket ramps inside the server's 60s idle
// window without repeated pong bursts that can exceed the write deadline.
const pingStartMs = Number(__ENV.WS_PING_START_MS || 5000);
// Close each socket a fixed time after it opens, before the server's 60s idle
// timeout. Closing sockets individually spreads the close handshake instead of
// firing one 10k-socket burst that can overrun the heartbeat window.
const socketLifetimeMs = Number(__ENV.WS_SOCKET_LIFETIME_MS || 0);
// One keepalive per socket, timed from its own open. Because sockets open on a
// steady cadence the pings and pongs are spread instead of arriving as a 10k
// burst, which can exceed the server's write deadline.
const socketPingMs = Number(__ENV.WS_SOCKET_PING_MS || 0);
const socketErrors = new Counter('ws_load_errors');
const opened = new Counter('ws_opened_total');
const hellos = new Counter('ws_hello_total');
const unexpectedCloses = new Counter('ws_unexpected_close');
const ticketErrors = new Counter('ws_ticket_errors');
const pingErrors = new Counter('ws_ping_errors');
const messageErrors = new Counter('ws_message_errors');
const socketErrorEvents = new Counter('ws_socket_error_events');
const closeErrors = new Counter('ws_close_errors');
const closeCodes = new Counter('ws_close_codes');

export const options = {
  scenarios: {
    sockets: {
      executor: 'per-vu-iterations',
      vus: targetVUs,
      iterations: 1,
      maxDuration: __ENV.WS_MAX_DURATION || '10m',
    },
  },
  thresholds: {
    checks: ['rate==1'],
    ws_load_errors: ['count==0'],
    ws_unexpected_close: ['count==0'],
    ws_opened_total: [`count==${socketsTotal}`],
    ws_hello_total: [`count==${socketsTotal}`],
  },
};

export default function () {
  const sockets = [];
  const first = rowOffset + (__VU - 1) * socketsPerVU;
  const expected = Math.max(0, Math.min(socketsPerVU, socketsTotal, rows.length - first));
  const closeState = { closed: false, finishing: false, deadline: null };
  closeState.deadline = setTimeout(() => closeAll(sockets, closeState), closeDeadlineMs);

  let index = 0;
  let helloCount = 0;

  const finish = () => {
    if (closeState.finishing) {
      return;
    }
    closeState.finishing = true;
    setTimeout(() => closeAll(sockets, closeState), holdSeconds * 1000);
  };

  const issueNext = () => {
    if (
      closeState.closed ||
      index >= socketsPerVU ||
      first + index >= rows.length ||
      index >= socketsTotal
    ) {
      return;
    }

    const row = rows[first + index];
    index += 1;
    check(null, {
      'ticket available': () => typeof row.ticket === 'string' && row.ticket.length > 0,
    });
    if (!row.ticket) {
      socketErrors.add(1);
      ticketErrors.add(1);
      setTimeout(issueNext, ticketIntervalMs);
      return;
    }

    const state = {
      ws: null,
      open: false,
      closed: false,
      lifeTimer: null,
      keepaliveTimer: null,
    };
    const socket = new WebSocket(socketURL(row.ticket), undefined, {
      headers: socketHeaders(row.client_ip),
    });
    state.ws = socket;
    socket.addEventListener('open', () => {
      state.open = true;
      opened.add(1);
      if (socketPingMs > 0) {
        state.keepaliveTimer = setTimeout(() => {
          state.keepaliveTimer = null;
          if (!state.closed) {
            safePing(state);
          }
        }, socketPingMs);
      }
      if (socketLifetimeMs > 0) {
        state.lifeTimer = setTimeout(() => {
          state.lifeTimer = null;
          if (!state.closed) {
            try {
              state.ws.close();
            } catch {
              socketErrors.add(1);
              closeErrors.add(1);
            }
          }
        }, socketLifetimeMs);
      }
    });
    socket.addEventListener('message', (event) => {
      try {
        const frame = JSON.parse(event.data);
        if (frame.type === 'hello') {
          hellos.add(1);
          helloCount += 1;
          if (helloCount === expected && sockets.length === expected) {
            finish();
          }
        }
      } catch {
        socketErrors.add(1);
        messageErrors.add(1);
      }
    });
    socket.addEventListener('error', () => {
      socketErrors.add(1);
      socketErrorEvents.add(1);
    });
    socket.addEventListener('close', (event) => {
      state.closed = true;
      if (state.lifeTimer !== null) {
        clearTimeout(state.lifeTimer);
        state.lifeTimer = null;
      }
      if (state.keepaliveTimer !== null) {
        clearTimeout(state.keepaliveTimer);
        state.keepaliveTimer = null;
      }
      closeCodes.add(1, { code: String(event.code) });
      if (event.code !== 1000 && event.code !== 1005) {
        unexpectedCloses.add(1);
      }
    });
    sockets.push(state);
    setTimeout(issueNext, ticketIntervalMs);
  };

  // One heartbeat timer per VU, not one per socket. Ten thousand independent
  // rescheduling timers starve the JS event loop and let early sockets drift
  // past the server's 60s idle window.
  if (pingIntervalMs > 0) {
    const pingAll = () => {
      for (const state of sockets) {
        if (state.open && !state.closed) {
          safePing(state);
        }
      }
    };
    closeState.pingStart = setTimeout(
      () => {
        pingAll();
        closeState.pingInterval = setInterval(pingAll, pingIntervalMs);
      },
      pingStartMs + (((__VU - 1) * 137) % 10000),
    );
  }

  issueNext();
}

function closeAll(sockets, closeState) {
  if (closeState.closed) {
    return;
  }
  closeState.closed = true;
  if (closeState.deadline !== null) {
    clearTimeout(closeState.deadline);
    closeState.deadline = null;
  }
  if (closeState.pingStart) {
    clearTimeout(closeState.pingStart);
    closeState.pingStart = null;
  }
  if (closeState.pingInterval) {
    clearInterval(closeState.pingInterval);
    closeState.pingInterval = null;
  }
  for (const state of sockets) {
    state.closed = true;
    if (state.lifeTimer !== null) {
      clearTimeout(state.lifeTimer);
      state.lifeTimer = null;
    }
    if (state.keepaliveTimer !== null) {
      clearTimeout(state.keepaliveTimer);
      state.keepaliveTimer = null;
    }
    try {
      state.ws.close();
    } catch {
      socketErrors.add(1);
      closeErrors.add(1);
    }
  }
}

function safePing(state) {
  try {
    state.ws.send(JSON.stringify({ type: 'ping' }));
  } catch {
    socketErrors.add(1);
    pingErrors.add(1);
  }
}
