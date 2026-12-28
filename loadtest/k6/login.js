// login: POST /auth/login of a seeded user at random. A login hashes the
// password with bcrypt, on purpose slow: the app hashes a few at once
// (PASSWORD_HASH_CONCURRENCY) and answers 503 SERVER_BUSY past
// PASSWORD_HASH_WAIT, so the steps are low by default.
//   make load SCENARIO=login RATES=1,2,4 STEP=30
import { options as stepOptions, record, summary, waitReady } from './lib.js';
import { login, randomUser } from './auth.js';

const NAMES = ['login'];

export const options = stepOptions(NAMES, [1, 2, 4]);

export function setup() {
  waitReady();
}

export default function () {
  record('login', login(randomUser()));
}

export const handleSummary = summary(NAMES);
