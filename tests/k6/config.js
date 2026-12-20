import { SharedArray } from 'k6/data';

const baseURL = (__ENV.BASE_URL || 'http://127.0.0.1:8080').replace(/\/$/, '');

export function apiURL(path) {
  return `${baseURL}${path}`;
}

export function socketURL(ticket) {
  return `${baseURL.replace(/^http/, 'ws')}/v1/realtime?ticket=${encodeURIComponent(ticket)}`;
}

export function parseRows(text) {
  // k6 runs the init context once per VU. A SharedArray parses the seed file
  // once per k6 process, which keeps high-VU runs (10k sockets) fast.
  return new SharedArray('load-rows', () =>
    text
      .split('\n')
      .map((line) => line.trim())
      .filter((line) => line.length > 0)
      .map((line) => JSON.parse(line)),
  );
}

export function authHeaders(token, clientIP) {
  return {
    Authorization: `Bearer ${token}`,
    'Content-Type': 'application/json',
    'X-Forwarded-For': clientIP,
    'X-Nova-Client': __ENV.NOVA_CLIENT || 'ios',
  };
}

export function socketHeaders(clientIP) {
  return { 'X-Forwarded-For': clientIP };
}
