// Runs the example bot against signed requests built the way the server builds them.
// node --test examples/bot/bot.test.mjs
import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import { createServer } from 'node:http';
import { after, before, test } from 'node:test';
import { createBot, threadRoot, verifySignature } from './bot.mjs';

const EVENT_SECRET = 'whsec_events-test';
const COMMAND_SECRET = 'whsec_commands-test';
const sign = (secret, body, ts = Math.floor(Date.now() / 1000)) => ({
  'X-Signature-Timestamp': String(ts),
  'X-Signature': `v1=${createHmac('sha256', secret).update(`v1:${ts}:${body}`).digest('hex')}`,
});

const calls = [];
const fakeFetch = async (url, init) => {
  calls.push({ url: String(url), method: init.method, auth: init.headers.Authorization, body: JSON.parse(init.body) });
  return new Response(JSON.stringify({ message: { id: 'm2' } }), { status: 201 });
};
let base;
const handle = createBot({ apiUrl: 'http://chat.example', token: 'bot_test', eventSecret: EVENT_SECRET, commandSecret: COMMAND_SECRET, fetch: fakeFetch, log: () => {} });
const server = createServer((req, res) => void handle(req, res));
before(() => new Promise((ok) => server.listen(0, '127.0.0.1', () => { base = `http://127.0.0.1:${server.address().port}`; ok(); })));
after(() => server.close());

const post = (path, secret, obj, ts) => {
  const body = JSON.stringify(obj);
  return fetch(base + path, { method: 'POST', headers: { 'Content-Type': 'application/json', ...sign(secret, body, ts) }, body });
};

const mention = {
  id: 'e1', type: 'mention', created_at: '2026-12-15T10:00:00.000Z', bot_id: 'b1',
  data: { conversation: { id: 'c1', type: 'public_channel' }, message: { id: 'm1', conversation_id: 'c1', stream_id: 'c1', body: '[@Helper](mention:user:b1) deploy now' } },
};

test('verifies signatures and rejects stale or wrong ones', () => {
  const body = '{"a":1}';
  const now = 1_800_000_000;
  const h = (o) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k.toLowerCase(), v]));
  assert.equal(verifySignature('s', h(sign('s', body, now)), Buffer.from(body), now), true);
  assert.equal(verifySignature('other', h(sign('s', body, now)), Buffer.from(body), now), false);
  assert.equal(verifySignature('s', h(sign('s', body, now - 600)), Buffer.from(body), now), false);
  assert.equal(verifySignature('s', h(sign('s', body, now)), Buffer.from('{"a":2}'), now), false);
  assert.equal(verifySignature('s', {}, Buffer.from(body), now), false);
});

test('answers a mention in its thread once, however often the event is delivered', async () => {
  calls.length = 0;
  assert.equal((await post('/events', EVENT_SECRET, mention)).status, 200);
  assert.equal((await post('/events', EVENT_SECRET, mention)).status, 200); // a retry
  assert.equal(calls.length, 1);
  assert.deepEqual(calls[0], { url: 'http://chat.example/api/v1/threads/m1/messages', method: 'POST', auth: 'Bearer bot_test', body: { client_msg_no: 'reply-e1', body: 'You said: @Helper deploy now' } });
  assert.equal(threadRoot({ id: 'm5', conversation_id: 'c1', stream_id: 'm1' }), 'm1');
});

test('refuses unsigned requests and the other secret', async () => {
  assert.equal((await post('/events', COMMAND_SECRET, { ...mention, id: 'e2' })).status, 401);
  assert.equal((await fetch(`${base}/events`, { method: 'POST', body: '{}' })).status, 401);
  assert.equal((await post('/events', EVENT_SECRET, { ...mention, id: 'e3' }, Math.floor(Date.now() / 1000) - 3600)).status, 401);
});

test('answers slash commands for the caller or in the channel', async () => {
  const cmd = { type: 'slash_command', invocation_id: 'i1', command: '/hello', text: 'there', user: { id: 'u1', display_name: 'Ann' }, conversation: { id: 'c1', type: 'public_channel' }, thread_root_id: null, bot_id: 'b1', created_at: '2026-12-15T10:00:00.000Z' };
  let r = await post('/commands', COMMAND_SECRET, cmd);
  assert.deepEqual(await r.json(), { response_type: 'ephemeral', text: 'Hello Ann, you typed: there' });
  r = await post('/commands', COMMAND_SECRET, { ...cmd, text: 'public Ship it' });
  assert.deepEqual(await r.json(), { response_type: 'in_channel', text: 'Ship it' });
  assert.equal((await post('/commands', EVENT_SECRET, cmd)).status, 401);
});
