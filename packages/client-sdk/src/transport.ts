import type { ClientFrame, ServerFrame } from './types.js';

/** What the sync client needs from a socket. A fake implements this in tests. */
export interface Transport {
  connect(h: { onOpen(): void; onFrame(f: ServerFrame): void; onClose(code: number): void }): void;
  send(frame: ClientFrame): void;
  close(code?: number): void;
}

export interface WsTransportOptions {
  url: string;
  WebSocketImpl?: typeof WebSocket;
}

/** Browser WebSocket transport. Frames are JSON text only; anything else is ignored. */
export class WebSocketTransport implements Transport {
  private ws: WebSocket | null = null;
  constructor(private o: WsTransportOptions) {}
  connect(h: { onOpen(): void; onFrame(f: ServerFrame): void; onClose(code: number): void }) {
    const Impl = this.o.WebSocketImpl ?? WebSocket;
    const ws = new Impl(this.o.url);
    this.ws = ws;
    ws.onopen = () => h.onOpen();
    ws.onmessage = (ev) => {
      if (typeof ev.data !== 'string') return;
      try {
        const f = JSON.parse(ev.data);
        if (f && typeof f === 'object' && typeof f.type === 'string') h.onFrame({ type: f.type, id: f.id, data: f.data ?? {} });
      } catch {
        /* ignore malformed frame */
      }
    };
    ws.onclose = (ev) => h.onClose(ev.code);
    ws.onerror = () => { /* close follows */ };
  }
  send(frame: ClientFrame) {
    if (this.ws && this.ws.readyState === 1) this.ws.send(JSON.stringify(frame));
  }
  close(code = 1000) {
    try { this.ws?.close(code); } catch { /* already closed */ }
  }
}

export function wsUrl(loc: { protocol: string; host: string }, path = '/ws'): string {
  return `${loc.protocol === 'https:' ? 'wss:' : 'ws:'}//${loc.host}${path}`;
}
