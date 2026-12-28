// refresh: POST /auth/refresh, the rotation of the refresh token. setup logs
// a seeded user at random in for each virtual user the steps may have,
// before the steps, so they measure the refreshes alone; each virtual user then
// refreshes the token of its own user over and over, keeping the new one. A
// 401, its session revoked, logs it in again, in the rows of login.
//   make load SCENARIO=refresh RATES=20,50,100 STEP=30
import exec from 'k6/execution';
import { fail } from 'k6';
import { maxVUs, options as stepOptions, record, summary, waitReady } from './lib.js';
import { USERS, distinctUsers, login, refresh, sessions, tokens } from './auth.js';

const NAMES = ['login', 'refresh'];
// a refresh takes milliseconds: a few virtual users keep up with each step
const VUS = { preAllocated: 10, max: 20 };

export const options = stepOptions(NAMES, [20, 50, 100], VUS);

export function setup() {
  waitReady();
  const count = maxVUs(VUS);
  if (count > USERS) fail(`setup: ${count} virtual users, more than the ${USERS} seeded users`);
  const users = distinctUsers(count);
  return { users, refreshTokens: sessions(users).map((pair) => pair.refresh) };
}

// session is the refresh token of the user of this virtual user, which it
// alone uses: a token used twice revokes its session
let session = null;

export default function (data) {
  const i = exec.vu.idInTest - 1;
  if (session === null) session = data.refreshTokens[i];
  if (session === undefined) {
    const res = login(data.users[i]);
    record('login', res);
    const pair = tokens(res);
    session = pair ? pair.refresh : undefined;
    return;
  }
  const res = refresh(session);
  record('refresh', res);
  if (res.status === 200) {
    session = tokens(res).refresh;
  } else if (res.status === 401) {
    session = undefined;
  }
}

export const handleSummary = summary(NAMES);
