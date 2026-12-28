// The parts of the scenarios of make load: the steps of constant rate, the
// record of each response, the wait for the app and the summary.
//
// A scenario runs RATES (requests a second, comma separated; empty, the
// steps of the scenario) one after the other, for STEP seconds each; it fails, and make load with it, when a step
// has a p99 over P99_MS or more than MAX_ERROR_RATE of its requests failing
// on the server's side (5xx, or no response). A 429 of the rate limit or a
// 4xx is counted apart, not as a failure.
import http from 'k6/http';
import { sleep } from 'k6';
import { Counter, Rate, Trend } from 'k6/metrics';

export const BASE = __ENV.BASE || 'http://app:4000';
export const SCENARIO = __ENV.SCENARIO || 'smoke';
export const STEP = positive('STEP', __ENV.STEP || '30');
// the rates of the steps: RATES, or those of the scenario (see options)
let RATES = [];
const P99_MS = positive('P99_MS', __ENV.P99_MS || '500', true);
const MAX_ERROR_RATE = positive('MAX_ERROR_RATE', __ENV.MAX_ERROR_RATE || '0.01', true);

// the classes of the responses, in the columns of the summary
const CLASSES = ['ok', 's429', 's4xx', 's5xx', 'err'];
const HEADERS = { ok: '2xx/3xx', s429: '429', s4xx: '4xx', s5xx: '5xx', err: 'no resp' };

const latency = new Trend('latency', true);
const failures = new Rate('failures');
const counts = {};
for (const c of CLASSES) counts[c] = new Counter(c);

function positive(name, value, zero = false) {
  const n = Number(String(value).trim());
  if (!Number.isFinite(n) || n < 0 || (n === 0 && !zero)) {
    throw new Error(`${name}: ${JSON.stringify(value)} is not a positive number`);
  }
  return n;
}

// maxVUs is the most virtual users the steps can have, together.
export function maxVUs(vus = {}) {
  return RATES.reduce((sum, rate) => sum + (vus.max || Math.min(rate * 10, 2000)), 0);
}

// classify is the class of a response: ok, s429, s4xx, s5xx or err (no
// response: refused, reset, timed out).
export function classify(res) {
  if (res.status === 0) return 'err';
  if (res.status === 429) return 's429';
  if (res.status >= 500) return 's5xx';
  if (res.status >= 400) return 's4xx';
  return 'ok';
}

// record counts the response of the request name, in the step it ran in.
export function record(name, res) {
  const tags = { name };
  const c = classify(res);
  counts[c].add(1, tags);
  failures.add(c === 's5xx' || c === 'err', tags);
  if (c !== 'err') latency.add(res.timings.duration, tags);
}

// clientIP is a random IP for X-Forwarded-For: each request comes from a
// client of its own, as the limits per IP of the app expect.
export function clientIP() {
  const byte = () => Math.floor(Math.random() * 254) + 1;
  return `100.${byte()}.${byte()}.${byte()}`;
}

// waitReady waits for /readyz of the app to answer 200, for up to two
// minutes: the database and the other services are up.
export function waitReady() {
  for (let i = 0; i < 120; i++) {
    const res = http.get(`${BASE}/readyz`, { timeout: '2s', tags: { name: 'setup' } });
    if (res.status === 200) return;
    sleep(1);
  }
  throw new Error(`${BASE}/readyz did not answer 200 in two minutes`);
}

// options are the options of a scenario that sends the requests of names:
// a step of constant rate per rate of RATES (or of rates, when RATES is
// empty), each tagged with its index. vus bounds the virtual users of each
// step: by default up to ten for each request a second.
export function options(names, rates = [50, 100, 200], vus = {}) {
  const given = (__ENV.RATES || '').trim();
  RATES = given ? given.split(',').map((rate) => positive('RATES', rate)) : rates;
  const scenarios = {};
  const thresholds = {};
  RATES.forEach((rate, i) => {
    scenarios[`step${i}`] = {
      executor: 'constant-arrival-rate',
      rate,
      timeUnit: '1s',
      duration: `${STEP}s`,
      startTime: `${i * STEP}s`,
      preAllocatedVUs: vus.preAllocated || Math.min(rate, 200),
      maxVUs: vus.max || Math.min(rate * 10, 2000),
      gracefulStop: '10s',
      tags: { step: String(i) },
    };
    thresholds[`latency{step:${i}}`] = [`p(99)<${P99_MS}`];
    thresholds[`failures{step:${i}}`] = [`rate<=${MAX_ERROR_RATE}`];
    // the rows of the summary: k6 keeps a tagged metric only with a threshold
    for (const name of names) {
      thresholds[`latency{name:${name},step:${i}}`] = ['p(99)>=0'];
      for (const c of CLASSES) thresholds[`${c}{name:${name},step:${i}}`] = ['count>=0'];
    }
  });
  return {
    scenarios,
    thresholds,
    setupTimeout: '150s',
    discardResponseBodies: true,
    summaryTrendStats: ['p(50)', 'p(95)', 'p(99)', 'max'],
  };
}

function pad(value, width) {
  return String(value).padStart(width);
}

function ms(metric, stat) {
  return metric ? metric.values[stat].toFixed(1) : '-';
}

// summary prints a row per step and request, and the steps that failed, and
// writes the whole data of k6 to loadtest/results/SCENARIO-<time>.json.
export function summary(names) {
  return (data) => {
    const m = data.metrics;
    const lines = [
      `scenario ${SCENARIO}: ${RATES.join(', ')} requests/s, ${STEP}s each; limits p99 < ${P99_MS} ms, failures <= ${MAX_ERROR_RATE * 100}%`,
      '',
      [pad('step', 4), pad('rate/s', 7), pad('request', 10), pad('count', 8), pad('p50 ms', 8), pad('p95 ms', 8), pad('p99 ms', 8),
        ...CLASSES.map((c) => pad(HEADERS[c], 8))].join(' '),
    ];
    RATES.forEach((rate, i) => {
      for (const name of names) {
        const n = (c) => (m[`${c}{name:${name},step:${i}}`] ? m[`${c}{name:${name},step:${i}}`].values.count : 0);
        const total = CLASSES.reduce((sum, c) => sum + n(c), 0);
        const lat = m[`latency{name:${name},step:${i}}`];
        lines.push([pad(i, 4), pad(rate, 7), pad(name, 10), pad(total, 8),
          pad(ms(lat, 'p(50)'), 8), pad(ms(lat, 'p(95)'), 8), pad(ms(lat, 'p(99)'), 8), ...CLASSES.map((c) => pad(n(c), 8))].join(' '));
      }
    });
    const failed = [];
    RATES.forEach((rate, i) => {
      const lat = m[`latency{step:${i}}`];
      if (lat && Object.values(lat.thresholds || {}).some((t) => !t.ok)) {
        failed.push(`step ${i} (${rate}/s): p99 ${ms(lat, 'p(99)')} ms, over ${P99_MS} ms`);
      }
      const f = m[`failures{step:${i}}`];
      if (f && Object.values(f.thresholds || {}).some((t) => !t.ok)) {
        failed.push(`step ${i} (${rate}/s): ${(f.values.rate * 100).toFixed(2)}% failed, over ${MAX_ERROR_RATE * 100}%`);
      }
    });
    lines.push('', failed.length ? `FAILED: ${failed.join('; ')}` : 'ok: every step within the limits', '');
    const stamp = new Date().toISOString().replace(/[:.]/g, '-');
    return {
      stdout: lines.join('\n'),
      [`/results/${SCENARIO}-${stamp}.json`]: JSON.stringify(data, null, 2),
    };
  };
}
