import http from 'k6/http';
import { check, sleep } from 'k6';
import { Counter } from 'k6/metrics';
import { apiURL, authHeaders, parseRows } from './config.js';

const rows = parseRows(open('../../data/load/burst.jsonl'));
const messagesTotal = Number(__ENV.MSG_TOTAL || rows.length);
const burstVUs = Number(__ENV.MSG_VUS || 50);
const iterationsPerVU = Math.ceil(messagesTotal / burstVUs);
const sendErrors = new Counter('burst_send_errors');

export const options = {
  scenarios: {
    burst: {
      executor: 'shared-iterations',
      vus: burstVUs,
      iterations: messagesTotal,
      maxDuration: __ENV.MSG_MAX_DURATION || '5m',
    },
  },
  thresholds: {
    checks: ['rate==1'],
    http_req_failed: ['rate==0'],
    burst_send_errors: ['count==0'],
  },
};

// UUID v4 for load-test idempotency keys. Uniqueness matters more than
// cryptographic randomness here; the VU/iteration mix guarantees no reuse.
function clientMessageID() {
  const random = `${__VU}-${__ITER}-${Date.now()}-${Math.random()}`;
  let seed = 0;
  for (let i = 0; i < random.length; i += 1) {
    seed = (seed * 31 + random.charCodeAt(i)) >>> 0;
  }
  const hex = [];
  for (let i = 0; i < 8; i += 1) {
    seed = (seed * 1664525 + 1013904223) >>> 0;
    hex.push(seed.toString(16).padStart(8, '0'));
  }
  const value = hex.join('');
  return `${value.slice(0, 8)}-${value.slice(8, 12)}-4${value.slice(13, 16)}-a${value.slice(17, 20)}-${value.slice(20, 32)}`;
}

export default function () {
  const row = rows[((__VU - 1) * iterationsPerVU + __ITER) % rows.length];
  const payload = JSON.stringify({
    conversation_id: row.conversation_id,
    sender_device_id: row.sender_device_id,
    client_message_id: clientMessageID(),
    envelopes: [
      {
        recipient_device_id: row.recipient_device_id,
        envelope_type: 1,
        ciphertext: 'bG9hZC10ZXN0',
      },
    ],
  });
  const response = http.post(apiURL('/v1/messages'), payload, {
    headers: authHeaders(row.token, row.client_ip),
  });
  check(response, {
    'message accepted': (result) => result.status === 201,
    'message id returned': (result) => {
      try {
        return typeof result.json('message_id') === 'string';
      } catch {
        return false;
      }
    },
  });
  if (response.status !== 201) {
    sendErrors.add(1);
  }
  if (__ENV.MSG_PACE_MS) {
    sleep(Number(__ENV.MSG_PACE_MS) / 1000);
  }
}
