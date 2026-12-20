import http from 'k6/http';
import { check } from 'k6';
import { Counter } from 'k6/metrics';
import { apiURL, authHeaders, parseRows } from './config.js';

const rows = parseRows(open('../../data/load/ws.jsonl'));
const readsTotal = Number(__ENV.FEED_TOTAL || 5000);
const feedVUs = Number(__ENV.FEED_VUS || 50);
const iterationsPerVU = Math.ceil(readsTotal / feedVUs);
const limit = Number(__ENV.FEED_LIMIT || 20);
const feedErrors = new Counter('feed_errors');

export const options = {
  scenarios: {
    feeds: {
      executor: 'shared-iterations',
      vus: feedVUs,
      iterations: readsTotal,
      maxDuration: __ENV.FEED_MAX_DURATION || '5m',
    },
  },
  thresholds: {
    checks: ['rate==1'],
    http_req_failed: ['rate==0'],
    feed_errors: ['count==0'],
  },
};

function validFeed(response) {
  if (response.status !== 200) {
    return false;
  }
  try {
    const body = response.json();
    return Array.isArray(body.items);
  } catch {
    return false;
  }
}

export default function () {
  const row = rows[((__VU - 1) * iterationsPerVU + __ITER) % rows.length];
  const headers = authHeaders(row.token, row.client_ip);

  const home = http.get(apiURL(`/v1/feed/home?limit=${limit}`), { headers });
  check(home, { 'home feed 200 with items array': validFeed });
  if (!validFeed(home)) {
    feedErrors.add(1);
  }

  const explore = http.get(apiURL(`/v1/feed/explore?limit=${limit}`), { headers });
  check(explore, { 'explore feed 200 with items array': validFeed });
  if (!validFeed(explore)) {
    feedErrors.add(1);
  }

  let cursor = null;
  try {
    cursor = home.json('next_cursor');
  } catch {
    // A missing cursor just means this response is single-page.
  }
  if (cursor) {
    const next = http.get(
      apiURL(`/v1/feed/home?limit=${limit}&cursor=${encodeURIComponent(cursor)}`),
      {
        headers,
      },
    );
    check(next, { 'cursor page 200 with items array': validFeed });
    if (!validFeed(next)) {
      feedErrors.add(1);
    }
  }
}
