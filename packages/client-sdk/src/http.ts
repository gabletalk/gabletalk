import { type ErrorBody, NetworkError, errorFromResponse } from './errors.js';

export interface HttpOptions {
  baseUrl?: string;
  fetch?: typeof fetch;
  /** Reads a cookie value; defaults to document.cookie. Used for the CSRF double-submit header. */
  getCookie?: (name: string) => string | undefined;
  /** Called when the server says the session is gone (401 SESSION_EXPIRED / UNAUTHENTICATED). */
  onUnauthenticated?: (code: string) => void;
}

export interface RequestOptions {
  query?: Record<string, string | number | boolean | undefined | null | Array<string | number>>;
  body?: unknown;
  form?: FormData;
  /** Send an Idempotency-Key header (creates). */
  idempotent?: boolean;
  signal?: AbortSignal;
  /** Return the raw Response instead of parsing JSON (CSV export). */
  raw?: boolean;
}

const WRITE = new Set(['POST', 'PUT', 'PATCH', 'DELETE']);

export function randomId(): string {
  const c = globalThis.crypto;
  if (c?.randomUUID) return c.randomUUID();
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`;
}

function defaultGetCookie(name: string): string | undefined {
  if (typeof document === 'undefined') return undefined;
  for (const part of document.cookie.split(';')) {
    const [k, ...v] = part.trim().split('=');
    if (k === name) return decodeURIComponent(v.join('='));
  }
  return undefined;
}

export class HttpClient {
  constructor(private opts: HttpOptions = {}) {}

  qs(query?: RequestOptions['query']): string {
    if (!query) return '';
    const p = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v === undefined || v === null || v === '') continue;
      if (Array.isArray(v)) v.forEach((x) => p.append(k, String(x)));
      else p.set(k, String(v));
    }
    const s = p.toString();
    return s ? `?${s}` : '';
  }

  async request<T = unknown>(method: string, path: string, o: RequestOptions = {}): Promise<T> {
    const headers: Record<string, string> = { Accept: 'application/json' };
    let body: BodyInit | undefined;
    if (o.form) body = o.form;
    else if (o.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      body = JSON.stringify(o.body);
    }
    if (WRITE.has(method)) {
      const csrf = (this.opts.getCookie ?? defaultGetCookie)('csrf_token');
      if (csrf) headers['X-CSRF-Token'] = csrf;
    }
    if (o.idempotent) headers['Idempotency-Key'] = randomId();
    const url = `${this.opts.baseUrl ?? ''}${path}${this.qs(o.query)}`;
    let res: Response;
    try {
      res = await (this.opts.fetch ?? fetch)(url, { method, headers, body, credentials: 'same-origin', signal: o.signal });
    } catch (e) {
      if ((e as Error)?.name === 'AbortError') throw e;
      throw new NetworkError(e);
    }
    if (!res.ok) {
      let parsed: ErrorBody | null = null;
      try {
        parsed = (await res.json()) as ErrorBody;
      } catch {
        /* non-JSON error body */
      }
      const err = errorFromResponse(res.status, parsed, res.headers.get('X-Request-Id'));
      if (err.status === 401 && ['SESSION_EXPIRED', 'UNAUTHENTICATED'].includes(err.code)) this.opts.onUnauthenticated?.(err.code);
      throw err;
    }
    if (o.raw) return res as unknown as T;
    if (res.status === 204) return undefined as T;
    const text = await res.text();
    return (text ? JSON.parse(text) : undefined) as T;
  }
}
