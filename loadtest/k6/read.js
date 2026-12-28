// read: GET /users/me, authenticated, with the access tokens of SESSIONS
// users at random that setup logs in once, before the steps. An access token lasts
// ACCESS_TOKEN_TTL (15m): a longer run gets 401s.
//   make load SCENARIO=read RATES=100,200,400 STEP=30
import { options as stepOptions, record, summary, waitReady } from './lib.js';
import { distinctUsers, me, sessions } from './auth.js';

const NAMES = ['me'];
const SESSIONS = 50;

export const options = stepOptions(NAMES, [50, 100, 200]);

export function setup() {
  waitReady();
  return { access: sessions(distinctUsers(SESSIONS)).map((pair) => pair.access) };
}

export default function (data) {
  const token = data.access[Math.floor(Math.random() * data.access.length)];
  record('me', me(token));
}

export const handleSummary = summary(NAMES);
