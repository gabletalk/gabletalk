// Example bot: receives signed events and slash commands, and answers through the REST API.
// Node.js 22 or later, standard library only. See README.md for setup.
import { createHmac, timingSafeEqual } from 'node:crypto';
import { createServer } from 'node:http';
import { fileURLToPath } from 'node:url';

const MAX_SKEW_S = 5 * 60;
const MAX_BODY = 1 << 20;

/**
 * Checks X-Signature against the raw body: v1=<hex HMAC-SHA256 of "v1:<timestamp>:<body>">.
 * Returns false for a bad signature or a timestamp more than five minutes away from now.
 */
export function verifySignature(secret, headers, rawBody, nowS = Math.floor(Date.now() / 1000)) {
  const ts = headers['x-signature-timestamp'];
  const sig = headers['x-signature'];
  if (typeof ts !== 'string' || typeof sig !== 'string' || !/^\d+$/.test(ts) || !sig.startsWith('v1=')) return false;
  if (Math.abs(nowS - Number(ts)) > MAX_SKEW_S) return false;
  const want = createHmac('sha256', secret).update(`v1:${ts}:`).update(rawBody).digest();
  const got = Buffer.from(sig.slice(3), 'hex');
  return got.length === want.length && timingSafeEqual(got, want);
}

/** Thread to answer in: the thread the message is in, or a new one under it. */
export function threadRoot(message) {
  return message.stream_id && message.stream_id !== message.conversation_id ? message.stream_id : message.id;
}

/** Calls the REST API with the bot token: api('POST', '/threads/...', body). */
export function makeApi({ apiUrl, token, fetch = globalThis.fetch }) {
  return async function api(method, path, body) {
    const res = await fetch(new URL(`/api/v1${path}`, apiUrl), {
      method,
      headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
    const data = res.status === 204 ? null : await res.json();
    if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${data?.error?.code ?? ''}`);
    return data;
  };
}

/** Mentions shown as plain @names. */
export const plainText = (body) => body.replace(/\[@([^\]]*)\]\(mention:[^)]*\)/g, '@$1').trim();

/**
 * The bot's request handler. options: apiUrl (the server's address), token (bot_...), eventSecret and
 * commandSecret (whsec_..., shown when the subscription and the command were created), fetch (for tests).
 */
export function createBot({ apiUrl, token, eventSecret, commandSecret, fetch = globalThis.fetch, log = console.log }) {
  const seen = new Set(); // event ids already handled: deliveries are retried with the same id
  const api = makeApi({ apiUrl, token, fetch });

  async function onEvent(ev) {
    if (seen.has(ev.id)) return;
    seen.add(ev.id);
    if (seen.size > 10000) seen.delete(seen.values().next().value);
    log(`event ${ev.type} ${ev.id}`);
    if (ev.type !== 'mention') return; // also: message.created, reaction.added, member.joined, ...
    const m = ev.data.message;
    const text = plainText(m.body);
    // client_msg_no makes the reply idempotent: a retried event cannot post it twice
    await api('POST', `/threads/${threadRoot(m)}/messages`, { client_msg_no: `reply-${ev.id}`, body: `You said: ${text}` });
  }

  function onCommand(cmd) {
    log(`command ${cmd.command} ${cmd.invocation_id}`);
    // Answer within 3 seconds. For longer work, answer now and post the result later with api().
    if (cmd.text.startsWith('public ')) return { response_type: 'in_channel', text: cmd.text.slice(7) };
    return { response_type: 'ephemeral', text: `Hello ${cmd.user.display_name}, you typed: ${cmd.text || '(nothing)'}` };
  }

  return async function handle(req, res) {
    const send = (status, body) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(body === undefined ? '' : JSON.stringify(body));
    };
    if (req.method !== 'POST' || (req.url !== '/events' && req.url !== '/commands')) return send(404, { error: 'not found' });
    const chunks = [];
    let size = 0;
    for await (const c of req) {
      size += c.length;
      if (size > MAX_BODY) return send(413, { error: 'too large' });
      chunks.push(c);
    }
    const raw = Buffer.concat(chunks);
    const secret = req.url === '/events' ? eventSecret : commandSecret;
    if (!verifySignature(secret, req.headers, raw)) return send(401, { error: 'bad signature' });
    const body = JSON.parse(raw.toString('utf8'));
    try {
      if (req.url === '/commands') return send(200, onCommand(body));
      await onEvent(body);
      return send(200, {});
    } catch (e) {
      log(`failed: ${e.message}`);
      return send(500, { error: 'failed' }); // the server retries the event later
    }
  };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const env = (k) => {
    const v = process.env[k];
    if (!v) { console.error(`set ${k}`); process.exit(2); }
    return v;
  };
  const handle = createBot({ apiUrl: env('API_URL'), token: env('BOT_TOKEN'), eventSecret: env('EVENT_SECRET'), commandSecret: env('COMMAND_SECRET') });
  const port = Number(process.env.PORT ?? 8787);
  const server = createServer((req, res) => void handle(req, res));
  server.listen(port, process.env.HOST ?? '127.0.0.1', () => console.log(`bot listening on port ${server.address().port}`));
}
