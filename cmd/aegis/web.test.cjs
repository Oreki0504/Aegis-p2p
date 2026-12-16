'use strict';

// Run with node --test cmd/aegis/web.test.cjs (Node 18+).
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { test } = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const vm = require('node:vm');

test('the window keeps one heartbeat open and reconnects only after it ends', async () => {
  const retries = [];
  const streams = [];
  const app = readFileSync(join(__dirname, 'web/app.js'), 'utf8');
  vm.runInNewContext(app, {
    document: {
      documentElement: { lang: 'en' },
      getElementById: () => ({ value: '' }),
      addEventListener() {},
    },
    location: { hash: '' },
    sessionStorage: { getItem: () => 'test' },
    setInterval() {},
    setTimeout: fn => retries.push(fn),
    fetch: async (path, options) => {
      if (path === '/api/state') return new Promise(() => {});
      assert.equal(path, '/api/alive');
      assert.equal(options.headers.Authorization, 'Bearer test');
      return new Response(new ReadableStream({
        start(controller) { streams.push(controller); },
      }));
    },
  });

  const ping = new TextEncoder().encode(': ping\n\n');
  for (let i = 0; i < 3; i++) {
    streams[0].enqueue(ping);
    await flush();
    assert.equal(retries.length, 0, 'scheduled a reconnect on a healthy stream');
    assert.ok(streams[0].desiredSize > 0, 'heartbeat data is not being drained');
  }
  streams[0].close();
  await flush();
  assert.equal(retries.length, 1);
  retries.shift()();
  await flush();
  assert.equal(streams.length, 2);
  streams[1].error(new Error('connection closed'));
  await flush();
  assert.equal(retries.length, 1);
});
