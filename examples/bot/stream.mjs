// Example bot over the WebSocket: no public address needed. It keeps one connection open with its
// token, answers mentions in their thread and reconnects after a network failure.
// Node.js 22 or later, standard library only (a minimal WebSocket client is below). See README.md.
import { createHash, randomBytes } from 'node:crypto';
import { EventEmitter } from 'node:events';
import { request as httpRequest } from 'node:http';
import { request as httpsRequest } from 'node:https';
import { fileURLToPath } from 'node:url';
import { makeApi, plainText, threadRoot } from './bot.mjs';

const WS_GUID = '258EAFA5-E914-47DA-95CA-C5AB0DC85B11';

/**
 * Opens a WebSocket with a bearer token (browsers cannot send this header; servers and scripts can).
 * Emits 'open', 'frame' (the parsed JSON of each text message) and 'close' (code).
 */
export function connect(apiUrl, token) {
  const ws = new EventEmitter();
  const url = new URL('/ws', apiUrl);
  const key = randomBytes(16).toString('base64');
  const req = (url.protocol === 'https:' ? httpsRequest : httpRequest)(url, {
    headers: { Connection: 'Upgrade', Upgrade: 'websocket', 'Sec-WebSocket-Version': '13', 'Sec-WebSocket-Key': key, Authorization: `Bearer ${token}` },
  });
  let socket = null;
  let closed = false;
  const close = (code) => {
    if (closed) return;
    closed = true;
    socket?.destroy();
    ws.emit('close', code);
  };
  req.on('response', (res) => { // no upgrade: the server refused (401, 403 SCOPE_REQUIRED, ...)
    res.resume();
    close(res.statusCode);
  });
  req.on('error', () => close(1006));
  req.on('upgrade', (res, sock, head) => {
    const accept = createHash('sha1').update(key + WS_GUID).digest('base64');
    if (res.headers['sec-websocket-accept'] !== accept) return close(1002);
    socket = sock;
    let buf = head;
    let parts = [];
    sock.on('data', (d) => {
      buf = Buffer.concat([buf, d]);
      for (;;) { // server frames are not masked
        if (buf.length < 2) return;
        const fin = buf[0] & 0x80;
        const op = buf[0] & 0x0f;
        let len = buf[1] & 0x7f;
        let off = 2;
        if (len === 126) { if (buf.length < 4) return; len = buf.readUInt16BE(2); off = 4; }
        else if (len === 127) { if (buf.length < 10) return; len = Number(buf.readBigUInt64BE(2)); off = 10; }
        if (buf.length < off + len) return;
        const payload = buf.subarray(off, off + len);
        buf = buf.subarray(off + len);
        if (op === 0x8) return close(payload.length >= 2 ? payload.readUInt16BE(0) : 1005);
        if (op === 0x9) { write(0xa, payload); continue; } // ping -> pong
        if (op === 0x1 || op === 0x0) {
          parts.push(payload);
          if (fin) {
            const text = Buffer.concat(parts).toString('utf8');
            parts = [];
            ws.emit('frame', JSON.parse(text));
          }
        }
      }
    });
    sock.on('close', () => close(1006));
    sock.on('error', () => close(1006));
    ws.emit('open');
  });
  function write(op, payload) { // client frames are masked
    const mask = randomBytes(4);
    const len = payload.length;
    const head = len < 126 ? Buffer.from([0x80 | op, 0x80 | len])
      : len < 65536 ? Buffer.from([0x80 | op, 0x80 | 126, len >> 8, len & 0xff])
      : Buffer.concat([Buffer.from([0x80 | op, 0x80 | 127]), (() => { const b = Buffer.alloc(8); b.writeBigUInt64BE(BigInt(len)); return b; })()]);
    const body = Buffer.from(payload);
    for (let i = 0; i < body.length; i++) body[i] ^= mask[i & 3];
    socket?.write(Buffer.concat([head, mask, body]));
  }
  ws.send = (obj) => write(0x1, Buffer.from(JSON.stringify(obj)));
  ws.close = () => { write(0x8, Buffer.from([0x03, 0xe8])); close(1000); };
  req.end();
  return ws;
}

/**
 * Runs the bot: answers mentions of itself in their thread. Returns { stop }.
 * The token needs conversations:read and messages:read to connect, and messages:write to answer.
 */
export function runStreamBot({ apiUrl, token, fetch = globalThis.fetch, log = console.log }) {
  const api = makeApi({ apiUrl, token, fetch });
  let stopped = false;
  let delay = 1000;
  let current = null;
  let heartbeat = null;

  function start() {
    const ws = connect(apiUrl, token);
    current = ws;
    let me = null;
    ws.on('frame', (f) => {
      if (f.type === 'hello') {
        me = f.data.user_id;
        delay = 1000;
        log('connected');
        // the server closes a connection that sends nothing for two ping intervals
        heartbeat = setInterval(() => ws.send({ type: 'ping', data: {} }), f.data.ping_interval_s * 1000);
        return;
      }
      if (f.type !== 'message.created') return;
      // Events that happen while the bot is disconnected are not replayed: catch up with the
      // sync endpoints after a reconnect if that matters, or use outbound events instead.
      const m = f.data.message;
      if (!me || m.sender_id === me || !m.mentions?.user_ids?.includes(me)) return;
      // client_msg_no keeps the reply single even if the frame were handled twice
      api('POST', `/threads/${threadRoot(m)}/messages`, { client_msg_no: `reply-${m.id}`, body: `You said: ${plainText(m.body)}` })
        .catch((e) => log(`reply failed: ${e.message}`));
    });
    ws.on('close', (code) => {
      clearInterval(heartbeat);
      if (stopped) return;
      // 4401: token revoked or bot deactivated; 401/403: refused. Retrying would not help.
      if (code === 4401 || code === 401 || code === 403) { log(`closed for good (${code})`); return; }
      log(`disconnected (${code}), retrying in ${delay / 1000} s`);
      setTimeout(start, delay);
      delay = Math.min(delay * 2, 60000);
    });
  }
  start();
  return { stop() { stopped = true; clearInterval(heartbeat); current?.close(); } };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const env = (k) => {
    const v = process.env[k];
    if (!v) { console.error(`set ${k}`); process.exit(2); }
    return v;
  };
  runStreamBot({ apiUrl: env('API_URL'), token: env('BOT_TOKEN') });
}
