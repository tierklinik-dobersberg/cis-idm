import assert from 'node:assert/strict';
import { after, before, describe, test } from 'node:test';
import { startServer } from '../lib/server.mjs';

/**
 * Sends a forward-auth request to /validate like traefik does for a request
 * to another service.
 */
async function validate(server, { origin, cookie, accept = 'application/json', method = 'POST' } = {}) {
  const headers = {
    'X-Forwarded-Method': method,
    'X-Forwarded-Proto': 'https',
    'X-Forwarded-Host': 'roster.example.com',
    'X-Forwarded-Uri': '/tkd.roster.v1.RosterService/GetRoster',
    Accept: accept,
  };
  if (origin) headers.Origin = origin;
  if (cookie) headers.Cookie = cookie;

  const res = await fetch(`${server.adminURL}/validate`, { headers, redirect: 'manual' });
  return {
    status: res.status,
    allowOrigin: res.headers.get('access-control-allow-origin'),
    allowCredentials: res.headers.get('access-control-allow-credentials'),
    location: res.headers.get('location'),
    body: await res.text(),
  };
}

/** Logs in and returns the access token cookie. */
async function login(server, username, password) {
  const res = await fetch(`${server.baseURL}/tkd.idm.v1.AuthService/Login`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ authType: 'AUTH_TYPE_PASSWORD', password: { username, password } }),
  });
  assert.equal(res.status, 200, await res.text());

  const cookie = res.headers.getSetCookie().find(c => c.startsWith('cis_idm_access='));
  assert.ok(cookie, 'no access token cookie');
  return cookie.split(';')[0];
}

describe('forward auth', () => {
  let server;
  let allowedOrigin;

  before(async () => {
    // short-lived access tokens to test expired tokens
    server = await startServer({ name: 'forward-auth', accessTokenTTL: '2s' });
    allowedOrigin = server.baseURL; // ui.public_url is always allowed
    await server.createUser({ username: 'alice', password: 'Test-Passw0rd!' });
  });

  after(async () => {
    await server?.stop();
  });

  test('API requests without a token are rejected as unauthenticated (401)', async () => {
    const res = await validate(server, { origin: allowedOrigin });

    // 401 is reported as Unauthenticated by connect clients, which refresh
    // the access token or redirect to the login page.
    assert.equal(res.status, 401);
    assert.match(JSON.parse(res.body).location, /\/login\?redirect=/);
  });

  test('API requests with an expired token are rejected as unauthenticated (401)', async () => {
    const cookie = await login(server, 'alice', 'Test-Passw0rd!');
    await new Promise(r => setTimeout(r, 3_000));

    const res = await validate(server, { origin: allowedOrigin, cookie });
    assert.equal(res.status, 401);
    assert.match(JSON.parse(res.body).location, /\/refresh\?redirect=/);
  });

  test('authenticated requests denied by policy are forbidden (403)', async () => {
    const cookie = await login(server, 'alice', 'Test-Passw0rd!');

    // forward_auth.default = "deny" and no policy allows the request
    const res = await validate(server, { origin: allowedOrigin, cookie });
    assert.equal(res.status, 403);
  });

  test('denied responses are readable by allowed origins only (CORS)', async () => {
    const allowed = await validate(server, { origin: allowedOrigin });
    assert.equal(allowed.allowOrigin, allowedOrigin);
    assert.equal(allowed.allowCredentials, 'true');

    const other = await validate(server, { origin: 'https://evil.example.com' });
    assert.equal(other.status, 401);
    assert.equal(other.allowOrigin, null);
  });

  test('browser navigations are still redirected to the login page', async () => {
    const res = await validate(server, { accept: 'text/html,application/xhtml+xml', method: 'GET' });
    assert.equal(res.status, 302);
    assert.match(res.location, /\/login\?redirect=/);
  });

  test('CORS preflight requests are passed through', async () => {
    const headers = {
      'X-Forwarded-Method': 'OPTIONS',
      'X-Forwarded-Proto': 'https',
      'X-Forwarded-Host': 'roster.example.com',
      'X-Forwarded-Uri': '/tkd.roster.v1.RosterService/GetRoster',
      Origin: allowedOrigin,
      'Access-Control-Request-Method': 'POST',
    };
    const res = await fetch(`${server.adminURL}/validate`, { headers });
    assert.equal(res.status, 200);
  });
});
