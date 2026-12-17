'use strict';

// Run with node --test cmd/aegis/web.test.cjs (Node 18+).
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { test } = require('node:test');
const { setImmediate: flush } = require('node:timers/promises');
const vm = require('node:vm');
const app = readFileSync(join(__dirname, 'web/app.js'), 'utf8');

test('the window keeps one heartbeat open and reconnects only after it ends', async () => {
  const retries = [];
  const streams = [];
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

const alice = '12D3KoAlpha1234567', bob = '12D3KoBravo7654321';
const submit = { preventDefault() {} };

async function contactsUI(aliases, saveStatus = 200, options = {}) {
  const writes = [], copied = [];
  let poll;
  const elements = new Map();
  function element() {
    return {
      value: '', children: [], classList: { add() {}, toggle() {} },
      setAttribute() {}, removeAttribute() {}, focus() {}, select() {},
      showModal() { this.open = true; }, close() { this.open = false; },
      querySelector(key) { return this[key] ??= {}; },
      replaceChildren() { this.children = []; },
      append(...nodes) { this.children.push(...nodes); },
      get childElementCount() { return this.children.length; },
    };
  }
  function $(id) {
    if (!elements.has(id)) elements.set(id, element());
    return elements.get(id);
  }
  $('me').parentElement = { previousElementSibling: element() };
  vm.runInNewContext(app, {
    document: { documentElement: { lang: options.lang || 'en' }, getElementById: $, createElement: element, addEventListener() {} },
    location: { hash: '' }, sessionStorage: { getItem: () => 'test' },
    TextEncoder, ArrayBuffer, setTimeout() {}, clearTimeout() {}, clearInterval() {},
    setInterval(fn, ms) { if (ms === 2000) poll = fn; },
    navigator: { clipboard: { writeText: text => copied.push(text) } },
    fetch: async (path, request) => {
      if (path === '/api/alive') return new Promise(() => {});
      if (path === '/api/state') return Response.json({
        id: 'local', contacts: [alice, bob], aliases, peers: [], messages: [], relay: options.relay,
      });
      if (path === '/api/pair') return options.pair(request);
      writes.push([path, JSON.parse(request.body)]);
      return Response.json({ via: 'queued' }, { status: saveStatus });
    },
  });
  await flush();
  const labels = () => $('list').children.map(button => button.children[1].textContent);
  const save = value => {
    $('aliasInput').value = value;
    return $('aliasForm').onsubmit(submit);
  };
  return { $, labels, save, writes, copied, poll, heading: $('heading').querySelector('h1') };
}

test('relay state follows polling without blocking pairing on a LAN', async () => {
  const options = { relay: 'connecting', pair: () => Response.json({ id: bob }) };
  const { $, poll, heading } = await contactsUI({}, 200, options);
  await $('importQR').onclick();
  assert.match($('relayStatus').textContent, /Connecting/);
  for (const [relay, label] of [['ready', /Relay ready/], ['direct', /direct/], ['unavailable', /unavailable/], ['off', /LAN-only/]]) {
    options.relay = relay;
    poll();
    await flush();
    assert.equal($('relayStatus').hidden, false);
    assert.match($('relayStatus').textContent, label);
  }
  $('codeInput').value = 'example';
  await $('pairCodeBtn').onclick();
  assert.equal($('pairing').open, false);
  assert.equal($('codeInput').value, '');
  assert.match(heading.textContent, /7654321/);
});

test('pasted invites show actionable errors, restore the controls and never display server text', async () => {
  let reason = 'peer_unregistered';
  const requests = [];
  const { $ } = await contactsUI({}, 200, {
    relay: 'ready',
    pair(request) {
      requests.push([request.headers['Content-Type'], request.body]);
      return Response.json({ error: reason }, { status: 422 });
    },
  });
  await $('importQR').onclick();
  $('codeInput').value = ' example ';
  $('pairCodeBtn').textContent = 'Pair';
  const pending = $('pairCodeBtn').onclick();
  assert.equal($('pairCodeBtn').textContent, 'Pairing...');
  assert.equal($('choose').disabled, true);
  await pending;
  assert.deepEqual(requests, [['text/plain', 'example']]);
  assert.match($('pairError').textContent, /versions match.*Relay ready/);
  assert.equal($('pairCodeBtn').textContent, 'Pair');
  assert.equal($('choose').disabled, false);
  assert.equal($('codeInput').readOnly, false);
  assert.equal($('pairing').open, true);
  for (reason of ['__proto__', 'private data', ['busy']]) {
    await $('pairCodeBtn').onclick();
    assert.match($('pairError').textContent, /^Pairing failed/);
  }
});

test('a PNG invite uses the same localized pairing diagnostics as a pasted code', async () => {
  const types = [];
  const { $ } = await contactsUI({}, 200, {
    lang: 'zh-CN', relay: 'ready',
    pair(request) {
      types.push(request.headers['Content-Type']);
      return Response.json({ error: 'incompatible' }, { status: 422 });
    },
  });
  await $('importQR').onclick();
  assert.match($('relayStatus').textContent, /中继已就绪/);
  $('file').files = [{ size: 4, arrayBuffer: async () => new ArrayBuffer(4) }];
  await $('file').onchange();
  const message = $('pairError').textContent;
  assert.match(message, /协议不兼容/);
  $('codeInput').value = 'example';
  await $('pairCodeBtn').onclick();
  assert.equal($('pairError').textContent, message);
  assert.deepEqual(types, ['image/png', 'text/plain']);
});

test('editing and clearing a nickname updates the conversation and searchable contact list', async () => {
  const { $, labels, save, writes, heading } = await contactsUI({ [alice]: 'Old' });
  $('editAlias').onclick();
  assert.equal($('aliasInput').value, 'Old');
  await save('  阿明 Alex  ');
  assert.equal(heading.textContent, '阿明 Alex');
  assert.equal($('aliasDialog').open, false);
  for (const query of ['aLeX', 'Alpha', alice]) {
    $('filter').value = query;
    $('filter').oninput();
    assert.deepEqual(labels(), ['阿明 Alex']);
  }
  $('editAlias').onclick();
  await save('  ');
  assert.deepEqual(writes, [
    ['/api/alias', { id: alice, alias: '阿明 Alex' }],
    ['/api/alias', { id: alice, alias: '' }],
  ]);
  assert.deepEqual(labels(), ['12D3Ko…1234567']);
  assert.equal(heading.textContent, '12D3Ko…1234567');
});

test('duplicate nicknames remain distinguishable and copy and send use the selected ID', async () => {
  const { $, labels, writes, copied, heading } = await contactsUI({ [alice]: 'Alex', [bob]: 'Alex' });
  const [first, second] = labels();
  assert.notEqual(first, second);
  assert.match(first, /Alex/);
  assert.match(second, /Alex/);
  $('list').children[1].onclick();
  assert.equal(heading.textContent, second);
  await $('copyPeer').onclick();
  $('text').value = 'hello';
  await $('composer').onsubmit(submit);
  assert.deepEqual(copied, [bob]);
  assert.deepEqual(writes, [['/api/send', { to: bob, text: 'hello' }]]);
});

test('overlong or rejected nicknames keep the previous name and allow retry', async () => {
  const { $, save, writes, heading } = await contactsUI({ [alice]: 'Alex' }, 500);
  $('editAlias').onclick();
  await save('🐈'.repeat(33));
  assert.equal(writes.length, 0);
  assert.equal($('aliasError').hidden, false);
  await save('🐈'.repeat(32));
  assert.equal(writes.length, 1);
  assert.equal($('aliasError').hidden, false);
  assert.equal($('aliasDialog').open, true);
  assert.equal($('aliasSave').disabled, false);
  assert.equal(heading.textContent, 'Alex');
});
