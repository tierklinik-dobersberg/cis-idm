// Starts an isolated cisidm instance (fresh database, free ports) for a test
// file and provides helpers to prepare test data using the admin API.

import { spawn } from 'node:child_process';
import { mkdtemp, writeFile, mkdir } from 'node:fs/promises';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const ROOT = resolve(import.meta.dirname, '..', '..');

/** Path of the userd binary under test, see e2e/build-userd.sh */
export const USERD_BIN = process.env.USERD_BIN || join(ROOT, 'e2e', '.bin', 'userd');

/** Directory for logs and screenshots of failed tests. */
export const ARTIFACTS_DIR = process.env.E2E_ARTIFACTS_DIR || join(ROOT, 'e2e', '.artifacts');

/** A role that is available in addition to idm_superuser. */
export const TEST_ROLE = { id: 'e2e-role', name: 'E2E Role' };

async function freePort() {
  return new Promise((res, rej) => {
    const srv = createServer();
    srv.unref();
    srv.on('error', rej);
    srv.listen(0, '127.0.0.1', () => {
      const { port } = srv.address();
      srv.close(() => res(port));
    });
  });
}

function config({ dir, publicPort, adminPort, registration, accessTokenTTL }) {
  return `
log_level    = "debug"
database_url = "file:${join(dir, 'idm.db')}"
registration = "${registration}"

server {
  domain          = "localhost"
  secure_cookies  = false
  public_listener = "127.0.0.1:${publicPort}"
  admin_listener  = "127.0.0.1:${adminPort}"
}

jwt {
  secret = "e2e-test-secret-not-for-production"
${accessTokenTTL ? `  access_token_ttl = "${accessTokenTTL}"` : ''}
}

ui {
  site_name  = "cisidm e2e"
  public_url = "http://localhost:${publicPort}"
}

policies {
  debug = false

  // only superusers are allowed to access other services via forward-auth
  policy "superuser" {
    content = <<EOT
    package cisidm.forward_auth
    import future.keywords.in

    allow {
      input.subject
      some role in input.subject.roles
      role.ID = "idm_superuser"
    }
    EOT
  }
}

forward_auth {
  default = "deny"
}

role "${TEST_ROLE.id}" {
  name = "${TEST_ROLE.name}"
}
`;
}

/**
 * Starts cisidm and waits until it serves requests.
 *
 * @param {{ name: string, registration?: 'public' | 'disabled' | 'token', accessTokenTTL?: string }} opts
 */
export async function startServer({ name, registration = 'public', accessTokenTTL }) {
  const dir = await mkdtemp(join(tmpdir(), `cisidm-e2e-${name}-`));
  const [publicPort, adminPort] = [await freePort(), await freePort()];

  const configFile = join(dir, 'config.hcl');
  await writeFile(configFile, config({ dir, publicPort, adminPort, registration, accessTokenTTL }));

  const logs = [];

  const proc = spawn(USERD_BIN, [], {
    cwd: dir,
    env: { ...process.env, CONFIG_FILE: configFile },
    stdio: ['ignore', 'pipe', 'pipe'],
  });
  proc.stdout.on('data', d => logs.push(d));
  proc.stderr.on('data', d => logs.push(d));

  let exited = false;
  const exitPromise = new Promise(res => proc.on('exit', (code, signal) => { exited = true; res({ code, signal }); }));

  const server = {
    baseURL: `http://localhost:${publicPort}`,
    adminURL: `http://127.0.0.1:${adminPort}`,
    dir,

    /** Calls a connect RPC on the admin API (which grants superuser permissions). */
    async admin(method, body = {}) {
      const res = await fetch(`${server.adminURL}/${method}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
      });
      const text = await res.text();
      if (!res.ok) {
        throw new Error(`admin ${method} failed with ${res.status}: ${text}`);
      }
      return text ? JSON.parse(text) : {};
    },

    /** Creates a user with a password and assigns the given roles. */
    async createUser({ username, password, displayName = username, roles = [] }) {
      const res = await server.admin('tkd.idm.v1.UserService/CreateUser', {
        profile: { user: { username, displayName } },
        password,
      });
      const id = res.profile.user.id;

      for (const roleId of roles) {
        await server.admin('tkd.idm.v1.RoleService/AssignRoleToUser', { roleId, userId: [id] });
      }

      return id;
    },

    /** Returns the server logs, e.g. to attach them to a failed test. */
    logs: () => Buffer.concat(logs).toString(),

    async saveLogs(testName) {
      await mkdir(ARTIFACTS_DIR, { recursive: true });
      const file = join(ARTIFACTS_DIR, `${testName.replace(/[^a-z0-9-]+/gi, '_')}.userd.log`);
      await writeFile(file, server.logs());
      return file;
    },

    /**
     * Stops the server like docker does: SIGTERM, then SIGKILL after 10 seconds.
     *
     * @returns {Promise<{ code: number | null, signal: string | null, durationMs: number }>}
     */
    async stop() {
      const start = Date.now();
      if (!exited) {
        proc.kill('SIGTERM');
      }
      const timeout = setTimeout(() => proc.kill('SIGKILL'), 10_000);
      const result = await exitPromise;
      clearTimeout(timeout);
      return { ...result, durationMs: Date.now() - start };
    },
  };

  // wait until the public server responds
  const deadline = Date.now() + 30_000;
  while (true) {
    if (exited) {
      throw new Error(`userd exited during startup:\n${server.logs()}`);
    }
    try {
      const res = await fetch(`${server.baseURL}/`);
      if (res.ok) {
        break;
      }
    } catch {
      // not yet listening
    }
    if (Date.now() > deadline) {
      await server.stop();
      throw new Error(`userd did not become ready in time:\n${server.logs()}`);
    }
    await new Promise(r => setTimeout(r, 100));
  }

  return server;
}
