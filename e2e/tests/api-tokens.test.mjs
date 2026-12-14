import assert from 'node:assert/strict';
import { after, before, describe, test } from 'node:test';
import { loginWithPassword, waitForPath, withBrowser } from '../lib/browser.mjs';
import { startServer, TEST_ROLE } from '../lib/server.mjs';

/** Calls Introspect authenticated with an API token. */
async function introspect(server, token) {
  const res = await fetch(`${server.baseURL}/tkd.idm.v1.AuthService/Introspect`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${token}` },
    body: '{}',
  });
  const body = await res.json().catch(() => ({}));
  return { status: res.status, roles: (body.profile?.roles || []).map(r => r.id).sort() };
}

describe('API tokens', () => {
  let server;

  before(async () => {
    server = await startServer({ name: 'api-tokens' });
    await server.createUser({
      username: 'alice',
      password: 'Test-Passw0rd!',
      roles: ['idm_superuser', TEST_ROLE.id],
    });
  });

  after(async () => {
    await server?.stop();
  });

  test('create a token limited to a role, use it and revoke it', { timeout: 120_000 }, async () => {
    await withBrowser('api-tokens', server, {}, async ({ page }) => {
      await loginWithPassword(page, server.baseURL, 'alice', 'Test-Passw0rd!');

      // the security settings link to the API tokens page
      await page.goto(`${server.baseURL}/security`, { waitUntil: 'networkidle0' });
      await page.click('::-p-text(API Tokens verwalten)');
      await waitForPath(page, '/security/api-tokens');
      await page.waitForSelector('::-p-text(Keine API Tokens vorhanden.)');

      // all roles of the user are offered
      const roles = await page.$$eval('label', ls => ls.map(l => l.textContent.trim()).sort());
      assert.deepEqual(roles, [TEST_ROLE.name, 'idm_superuser'].sort());

      // create a token limited to the test role
      await page.type('input[name=description]', 'e2e token');
      await page.select('select[name=expiry]', await page.$eval('select[name=expiry] option', o => o.value)); // 30 days
      for (const label of await page.$$('label')) {
        if (await label.evaluate(l => l.textContent.trim()) === TEST_ROLE.name) {
          await (await label.$('input[type=checkbox]')).click();
        }
      }
      await page.click('form button[type=submit]');

      // the token is shown once
      await page.waitForSelector('input[readonly]');
      const token = await page.$eval('input[readonly]', i => i.value);
      assert.match(token, /^it\./);

      // and listed with its expiry
      await page.waitForSelector('::-p-text(e2e token)');
      const listed = await page.$$eval('li', lis => lis.map(li => li.innerText).filter(t => t.includes('e2e token')));
      assert.equal(listed.length, 1);
      assert.match(listed[0], /Läuft ab:/);

      // the token only grants the selected role
      assert.deepEqual(await introspect(server, token), { status: 200, roles: [TEST_ROLE.id] });

      // a role removed from the user is removed from the token as well
      const { profile } = await server.admin('tkd.idm.v1.UserService/GetUser', { name: 'alice' });
      await server.admin('tkd.idm.v1.RoleService/UnassignRoleFromUser', { roleId: TEST_ROLE.id, userId: [profile.user.id] });
      assert.deepEqual(await introspect(server, token), { status: 200, roles: [] });
      await server.admin('tkd.idm.v1.RoleService/AssignRoleToUser', { roleId: TEST_ROLE.id, userId: [profile.user.id] });

      // the token is hidden after confirming
      await page.click('::-p-text(Fertig)');
      assert.equal(await page.$('input[readonly]'), null);

      // revoke with confirmation
      await page.click('::-p-text(Widerrufen)');
      await page.click('::-p-text(Wirklich widerrufen)');
      await page.waitForSelector('::-p-text(Keine API Tokens vorhanden.)');

      assert.equal((await introspect(server, token)).status, 401);
    });
  });
});
