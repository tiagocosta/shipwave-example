// smoke: /livez and /readyz, one after the other. /livez measures the HTTP
// stack of the app alone; /readyz also pings the database and Redis.
//   make load SCENARIO=smoke RATES=50,100,200 STEP=30
import http from 'k6/http';
import exec from 'k6/execution';
import { BASE, options as stepOptions, record, summary, waitReady } from './lib.js';

const NAMES = ['livez', 'readyz'];

export const options = stepOptions(NAMES);

export function setup() {
  waitReady();
}

export default function () {
  const name = NAMES[exec.scenario.iterationInTest % NAMES.length];
  record(name, http.get(`${BASE}/${name}`, { tags: { name } }));
}

export const handleSummary = summary(NAMES);
