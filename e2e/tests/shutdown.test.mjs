import assert from 'node:assert/strict';
import { test } from 'node:test';
import { startServer } from '../lib/server.mjs';

// Waiting for in-flight requests (HTTP/1.1 and h2c) is covered by the unit
// tests of pkg/server in github.com/tierklinik-dobersberg/apis.
test('shuts down gracefully on SIGTERM', { timeout: 60_000 }, async () => {
  const server = await startServer({ name: 'shutdown' });

  // leave an idle keep-alive connection open, it must not delay the shutdown
  const res = await fetch(`${server.baseURL}/`, { keepalive: true });
  assert.equal(res.status, 200);
  await res.text();

  const result = await server.stop();

  if (result.code !== 0) {
    await server.saveLogs('shutdown');
  }

  // exits on its own instead of being killed by the signal, and well before
  // docker would kill it (10 seconds)
  assert.deepEqual({ code: result.code, signal: result.signal }, { code: 0, signal: null });
  assert.ok(result.durationMs < 8_000, `shutdown took ${result.durationMs}ms`);

  const logs = server.logs();
  assert.match(logs, /msg="shutting down"/);
  assert.match(logs, /msg="servers shut down"/);
  assert.match(logs, /msg="shutdown complete"/);
});
