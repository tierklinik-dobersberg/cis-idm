// Browser helpers for the cisidm end-to-end tests.

import { existsSync } from 'node:fs';
import { mkdir, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import puppeteer from 'puppeteer-core';
import { ARTIFACTS_DIR } from './server.mjs';

function chromePath() {
  if (process.env.CHROME_PATH) {
    return process.env.CHROME_PATH;
  }

  const candidates = [
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  ];

  const found = candidates.find(p => existsSync(p));
  if (!found) {
    throw new Error('no Chrome/Chromium found, set CHROME_PATH');
  }
  return found;
}

/**
 * Launches a headless browser with a single page.
 *
 * @param {{ autofill?: boolean }} opts autofill=false makes passkey autofill
 *   (conditional mediation) unavailable so the login page falls back to the
 *   "login with your device" button.
 */
export async function launch({ autofill = true } = {}) {
  const browser = await puppeteer.launch({
    executablePath: chromePath(),
    headless: true,
    // the sandbox does not work in most CI environments
    args: ['--no-sandbox', '--window-size=1200,1400'],
    defaultViewport: { width: 1200, height: 1400 },
  });

  const page = await browser.newPage();

  // Collect browser console output and WebAuthn calls for failure reports.
  const consoleLog = [];
  page.on('console', async msg => {
    // serialize objects and errors instead of printing "JSHandle@object"
    const args = await Promise.all(msg.args().map(arg => arg.evaluate(v => {
      if (v instanceof Error) return `${v.name}: ${v.message}`;
      if (typeof v === 'object' && v !== null) {
        try { return JSON.stringify(v); } catch { return String(v); }
      }
      return String(v);
    }).catch(() => '?')));
    consoleLog.push(`[${msg.type()}] ${args.length ? args.join(' ') : msg.text()}`);
  });
  page.on('pageerror', err => consoleLog.push(`[pageerror] ${err.message}`));

  if (!autofill) {
    await page.evaluateOnNewDocument(() => {
      if (window.PublicKeyCredential) {
        PublicKeyCredential.isConditionalMediationAvailable = async () => false;
      }
    });
  }

  await page.evaluateOnNewDocument(() => {
    if (!navigator.credentials) {
      return;
    }
    const get = navigator.credentials.get.bind(navigator.credentials);
    let n = 0;
    navigator.credentials.get = opts => {
      const id = ++n;
      console.log(`[webauthn] get #${id} mediation=${opts?.mediation || 'modal'} allowCredentials=${opts?.publicKey?.allowCredentials?.length ?? 0}`);
      return get(opts).then(
        r => { console.log(`[webauthn] get #${id} resolved`); return r; },
        e => { console.log(`[webauthn] get #${id} rejected: ${e.name}`); throw e; });
    };
  });

  return { browser, page, consoleLog };
}

/**
 * Adds a virtual platform authenticator (like Touch ID / Face ID) that
 * always confirms user presence and verification.
 *
 * Keep using the returned CDP session for other CDP commands: detaching a
 * session removes the virtual authenticator environment.
 */
export async function addVirtualAuthenticator(page) {
  const cdp = await page.createCDPSession();
  await cdp.send('WebAuthn.enable');
  const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  });

  return {
    cdp,
    async credentials() {
      return (await cdp.send('WebAuthn.getCredentials', { authenticatorId })).credentials;
    },
    /** Logs out by removing all cookies (local storage, i.e. known accounts, is kept). */
    async clearCookies() {
      await cdp.send('Network.clearBrowserCookies');
    },
  };
}

export const pathname = page => new URL(page.url()).pathname;

export async function waitForPath(page, path, timeout = 15_000) {
  await page.waitForFunction(p => location.pathname === p, { timeout }, path);
}

/** Logs in using username and password on the login page. */
export async function loginWithPassword(page, baseURL, username, password) {
  await page.goto(`${baseURL}/login`, { waitUntil: 'networkidle0' });
  await page.waitForSelector('input[name=username]:not(.hidden)');
  await page.type('input[name=username]:not(.hidden)', username);
  await page.click('button[type=submit]');
  await page.waitForSelector('input[name=password]:not(.hidden)');
  await page.type('input[name=password]:not(.hidden)', password);
  await page.click('button[type=submit]');
  await waitForPath(page, '/welcome');
}

/** Returns the username of the logged-in user (or undefined). */
export async function whoami(page) {
  return page.evaluate(async () => {
    const res = await fetch('/tkd.idm.v1.AuthService/Introspect', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{}',
    });
    if (!res.ok) {
      return undefined;
    }
    return (await res.json()).profile?.user?.username;
  });
}

/** Saves a screenshot and the browser console of a failed test. */
export async function saveFailureArtifacts(page, consoleLog, testName) {
  await mkdir(ARTIFACTS_DIR, { recursive: true });
  const base = join(ARTIFACTS_DIR, testName.replace(/[^a-z0-9-]+/gi, '_'));
  try {
    await page.screenshot({ path: `${base}.png`, fullPage: true });
  } catch {
    // the page might be gone
  }
  await writeFile(`${base}.console.log`, consoleLog.join('\n'));
}

/**
 * Runs fn with a new browser. If fn fails, a screenshot, the browser console
 * and the server logs are written to the artifacts directory.
 *
 * @param {string} name unique name of the test, used for artifact files
 */
export async function withBrowser(name, server, opts, fn) {
  const ctx = await launch(opts);
  try {
    await fn(ctx);
  } catch (err) {
    await saveFailureArtifacts(ctx.page, ctx.consoleLog, name);
    await server.saveLogs(name);
    throw err;
  } finally {
    await ctx.browser.close();
  }
}
