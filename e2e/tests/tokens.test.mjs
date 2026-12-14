import assert from 'node:assert/strict';
import { after, before, describe, test } from 'node:test';
import { startServer } from '../lib/server.mjs';

const TTL_SECONDS = 120;

async function call(server, method, body, cookie) {
  const headers = { 'Content-Type': 'application/json' };
  if (cookie) headers.Cookie = cookie;

  const res = await fetch(`${server.baseURL}/tkd.idm.v1.AuthService/${method}`, { method: 'POST', headers, body: JSON.stringify(body) });
  const text = await res.text();
  assert.equal(res.status, 200, text);

  const cookies = res.headers.getSetCookie().map(c => c.split(';')[0]).join('; ');
  return { message: JSON.parse(text), cookies };
}

/** Asserts that expiresAt is the configured access token TTL from now. */
function assertExpiresInTTL(expiresAt) {
  assert.ok(expiresAt, 'expiresAt must be set so clients can refresh the token in time');

  const remaining = (Date.parse(expiresAt) - Date.now()) / 1000;
  assert.ok(remaining > TTL_SECONDS - 10 && remaining <= TTL_SECONDS + 1, `token expires in ${remaining}s, expected ~${TTL_SECONDS}s`);
}

describe('access tokens', () => {
  let server;

  before(async () => {
    server = await startServer({ name: 'tokens', accessTokenTTL: `${TTL_SECONDS}s` });
    await server.createUser({ username: 'alice', password: 'Test-Passw0rd!' });
  });

  after(async () => {
    await server?.stop();
  });

  test('Login and RefreshToken report when the access token expires', async () => {
    const login = await call(server, 'Login', { authType: 'AUTH_TYPE_PASSWORD', password: { username: 'alice', password: 'Test-Passw0rd!' } });
    assertExpiresInTTL(login.message.accessToken?.expiresAt);

    const refresh = await call(server, 'RefreshToken', {}, login.cookies);
    assertExpiresInTTL(refresh.message.accessToken?.expiresAt);

    // Introspect reports the same expiry
    const access = refresh.cookies.split('; ').find(c => c.startsWith('cis_idm_access='));
    const introspect = await call(server, 'Introspect', {}, access);
    assertExpiresInTTL(introspect.message.validTime);
  });
});
