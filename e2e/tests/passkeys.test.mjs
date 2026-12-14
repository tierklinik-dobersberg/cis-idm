import assert from 'node:assert/strict';
import { after, before, describe, test } from 'node:test';
import {
  addVirtualAuthenticator,
  loginWithPassword,
  pathname,
  waitForPath,
  whoami,
  withBrowser,
} from '../lib/browser.mjs';
import { startServer } from '../lib/server.mjs';

/**
 * Logs in using a passkey from the virtual authenticator.
 *
 * autofill: the virtual authenticator answers the conditional mediation
 * request started by the login page like a user picking the passkey.
 *
 * button: autofill is not available, the user enters the username and
 * uses "Mit deinem Gerät anmelden".
 */
async function loginWithPasskey(page, baseURL, username, mode) {
  if (mode === 'autofill') {
    await page.goto(`${baseURL}/login`);
    await waitForPath(page, '/welcome');
    return;
  }

  await page.goto(`${baseURL}/login`, { waitUntil: 'networkidle0' });

  // a known account might be preselected
  if (!(await page.$('input[name=username]:not(.hidden)'))) {
    await page.click('::-p-text(Nicht dein Account? Verwende einen anderen.)');
  }
  await page.waitForSelector('input[name=username]:not(.hidden)');
  await page.type('input[name=username]:not(.hidden)', username);
  await page.click('button[type=submit]');

  await page.waitForSelector('::-p-text(Mit deinem Gerät anmelden)', { timeout: 10_000 });
  await page.click('::-p-text(Mit deinem Gerät anmelden)');
  await waitForPath(page, '/welcome');
}

const passkeyCount = page => page.$$eval('li', lis => lis.filter(li => li.innerText.includes('Type:')).length);

describe('passkeys', () => {
  let server;

  before(async () => {
    server = await startServer({ name: 'passkeys', registration: 'public' });
  });

  after(async () => {
    await server?.stop();
  });

  for (const mode of ['autofill', 'button']) {
    describe(`login via ${mode}`, () => {
      test('add a passkey in the security settings and log in with it', { timeout: 120_000 }, async () => {
        const username = `settings-${mode}`;
        await server.createUser({ username, password: 'Test-Passw0rd!' });

        await withBrowser(`passkeys-settings-${mode}`, server, { autofill: mode === 'autofill' }, async ({ page }) => {
          const authenticator = await addVirtualAuthenticator(page);

          await loginWithPassword(page, server.baseURL, username, 'Test-Passw0rd!');

          await page.goto(`${server.baseURL}/security`, { waitUntil: 'networkidle0' });
          assert.equal(await passkeyCount(page), 0);

          // the registration options are fetched in advance, the button is enabled afterwards
          await page.waitForFunction(() => {
            const button = [...document.querySelectorAll('button')].find(b => b.textContent.includes('Neues Gerät / Passkey'));
            return button && !button.disabled;
          }, { timeout: 10_000 });
          await page.click('::-p-text(Neues Gerät / Passkey)');

          await page.waitForFunction(() => [...document.querySelectorAll('li')].some(li => li.innerText.includes('Type:')), { timeout: 10_000 });
          assert.equal(await passkeyCount(page), 1);
          assert.equal((await authenticator.credentials()).length, 1);

          // log out and log in again using the passkey
          await authenticator.clearCookies();
          assert.equal(await whoami(page), undefined);

          await loginWithPasskey(page, server.baseURL, username, mode);
          assert.equal(await whoami(page), username);
        });
      });

      test('sign up with a passkey and log in with it', { timeout: 120_000 }, async () => {
        const username = `signup-${mode}`;

        await withBrowser(`passkeys-signup-${mode}`, server, { autofill: mode === 'autofill' }, async ({ page }) => {
          const authenticator = await addVirtualAuthenticator(page);

          await page.goto(`${server.baseURL}/registration`, { waitUntil: 'networkidle0' });
          await page.type('input[name=username]', username);
          await page.type('input[name=email]', `${username}@example.com`);

          // step 1 creates the account, step 2 the passkey
          await page.click('button[type=submit]');
          await page.waitForSelector('::-p-text(Passkey erstellen)', { timeout: 10_000 });
          await page.click('::-p-text(Passkey erstellen)');
          await waitForPath(page, '/login');
          assert.equal((await authenticator.credentials()).length, 1);

          await loginWithPasskey(page, server.baseURL, username, mode);
          assert.equal(await whoami(page), username, `logged in at ${pathname(page)}`);
        });
      });
    });
  }
});
