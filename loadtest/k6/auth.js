// The requests of the auth for the scenarios of make load, on the users of
// loadtest/seed/users.sql: load-1@example.com to load-2000@example.com.
// Each request comes from a client IP of its own (X-Forwarded-For), as the
// limits per IP of the app expect; the limit per account still applies, so a
// scenario spreads its logins over the users.
import http from 'k6/http';
import { BASE, clientIP } from './lib.js';

export const API = `${BASE}/api/v1`;
export const USERS = 2000;
export const PASSWORD = 'Load-test-123';

const JSON_HEADERS = { 'Content-Type': 'application/json' };

// email is the address of the seeded user n, from 1 to USERS.
export function email(n) {
  return `load-${n}@example.com`;
}

// randomUser is a seeded user at random.
export function randomUser() {
  return Math.floor(Math.random() * USERS) + 1;
}

// distinctUsers are count seeded users, each once, from one at random: the
// sessions of a run. A run after another uses others, mostly, so the limit
// per account of the logins (RATE_LIMIT_LOGIN_PER_ACCOUNT) is not reached.
export function distinctUsers(count) {
  const from = Math.floor(Math.random() * USERS);
  return Array.from({ length: count }, (_, i) => ((from + i) % USERS) + 1);
}

// sessions logs in each user of users, one after the other, and returns
// their tokens; it fails the run on a login that does not answer 200.
export function sessions(users) {
  return users.map((n) => {
    const res = login(n, 'setup');
    const pair = tokens(res);
    if (!pair) throw new Error(`setup: the login of ${email(n)} answered ${res.status} ${res.body}`);
    return pair;
  });
}

// login logs the user n in: POST /auth/login, with its password.
export function login(n, name = 'login') {
  return http.post(`${API}/auth/login`, JSON.stringify({ email: email(n), password: PASSWORD }), {
    headers: { ...JSON_HEADERS, 'X-Forwarded-For': clientIP() },
    responseType: 'text',
    tags: { name },
  });
}

// refresh trades a refresh token for new ones: POST /auth/refresh, the token
// in the body (REFRESH_TOKEN_TRANSPORT=both, in loadtest/load.env).
export function refresh(token, name = 'refresh') {
  return http.post(`${API}/auth/refresh`, JSON.stringify({ refresh_token: token }), {
    headers: { ...JSON_HEADERS, 'X-Forwarded-For': clientIP() },
    responseType: 'text',
    tags: { name },
  });
}

// me reads the account of the access token: GET /users/me.
export function me(accessToken, name = 'me') {
  return http.get(`${API}/users/me`, {
    headers: { Authorization: `Bearer ${accessToken}`, 'X-Forwarded-For': clientIP() },
    tags: { name },
  });
}

// tokens are the tokens of the answer of login or refresh, or null when it
// is no 200.
export function tokens(res) {
  if (res.status !== 200) return null;
  const data = res.json('data');
  return { access: data.access_token, refresh: data.refresh_token };
}
