import { describe, expect, it, vi } from 'vitest';
import { Api } from '../src/api.js';
import { AuthError, ConflictError, NetworkError, NotFoundError, RateLimitError, ValidationError, isApiError, isRetryable } from '../src/errors.js';

function api(res: () => Response | Promise<Response>, onUnauth = vi.fn()) {
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const a = new Api({
    fetch: (async (url: string, init: RequestInit) => { calls.push({ url, init }); return res(); }) as typeof fetch,
    getCookie: (n) => (n === 'csrf_token' ? 'tok' : undefined),
    onUnauthenticated: onUnauth,
  });
  return { a, calls, onUnauth };
}
const json = (status: number, body: unknown) => new Response(JSON.stringify(body), { status, headers: { 'X-Request-Id': 'req-1' } });

describe('REST client', () => {
  it('calls module endpoints through request, with the CSRF header on writes', async () => {
    const { a, calls } = api(() => json(200, { ok: true }));
    const r = await a.request<{ ok: boolean }>('POST', '/messages/m1/x', { target: 'zh-Hans' });
    expect(calls[0].url).toContain('/api/v1/messages/m1/x');
    expect(calls[0].init.method).toBe('POST');
    expect(JSON.parse(String(calls[0].init.body))).toEqual({ target: 'zh-Hans' });
    expect((calls[0].init.headers as Record<string, string>)['X-CSRF-Token']).toBe('tok');
    expect(r.ok).toBe(true);
    await a.request('GET', '/admin/x');
    expect(calls[1].init.method).toBe('GET');
    expect(calls[1].init.body).toBeUndefined();
  });

  it('me.update returns the user out of the {"user": ...} envelope PATCH /me answers', async () => {
    const { a, calls } = api(() => json(200, { user: { id: 'u1', display_name: 'Ann', title: 'Engineer' } }));
    const u = await a.me.update({ title: 'Engineer' });
    expect(calls[0].init.method).toBe('PATCH');
    expect(calls[0].url).toContain('/api/v1/me');
    expect(u.id).toBe('u1');
    expect(u.title).toBe('Engineer');
  });

  it('builds the stable file URLs', () => {
    const { a } = api(() => json(200, {}));
    expect(a.files.thumbUrl('f1')).toBe('/api/v1/files/f1/thumb');
    expect(a.files.inlineUrl('f 1')).toBe('/api/v1/files/f%201/inline');
    expect(new Api({ baseUrl: 'https://chat.example.com' }).files.thumbUrl('f1')).toBe('https://chat.example.com/api/v1/files/f1/thumb');
  });

  it('adds the CSRF header on writes only', async () => {
    const { a, calls } = api(() => json(200, { items: [] }));
    await a.auth.sessions();
    await a.auth.revokeOthers();
    expect((calls[0].init.headers as Record<string, string>)['X-CSRF-Token']).toBeUndefined();
    expect((calls[1].init.headers as Record<string, string>)['X-CSRF-Token']).toBe('tok');
  });

  it('adds Idempotency-Key to creates', async () => {
    const { a, calls } = api(() => json(201, { conversation: {}, membership: {} }));
    await a.conversations.create({ type: 'dm', user_id: 'u' });
    expect((calls[0].init.headers as Record<string, string>)['Idempotency-Key']).toBeTruthy();
  });

  it('maps error codes to typed errors', async () => {
    const cases: Array<[number, string, new (...a: any[]) => Error]> = [
      [401, 'INVALID_CREDENTIALS', AuthError], [404, 'NOT_FOUND', NotFoundError], [409, 'CHANNEL_NAME_TAKEN', ConflictError],
      [400, 'VALIDATION_FAILED', ValidationError], [429, 'RATE_LIMITED', RateLimitError],
    ];
    for (const [status, code, cls] of cases) {
      const { a } = api(() => json(status, { error: { code, message: 'm', details: { retry_after_s: 7 }, request_id: 'r' } }));
      const err = await a.me.get().catch((e) => e);
      expect(err).toBeInstanceOf(cls);
      expect(isApiError(err, code)).toBe(true);
      expect(err.requestId).toBe('r');
    }
    const { a } = api(() => json(429, { error: { code: 'RATE_LIMITED', message: 'x', details: { retry_after_s: 7 } } }));
    const e = (await a.me.get().catch((x) => x)) as RateLimitError;
    expect(e.retryAfterS).toBe(7);
    expect(isRetryable(e)).toBe(true);
  });

  it('wraps fetch failures as NetworkError (retryable) and signals expired sessions', async () => {
    const { a } = api(() => { throw new TypeError('boom'); });
    const err = await a.me.get().catch((e) => e);
    expect(err).toBeInstanceOf(NetworkError);
    expect(isRetryable(err)).toBe(true);
    const u = api(() => json(401, { error: { code: 'SESSION_EXPIRED', message: 'x' } }));
    await u.a.me.get().catch(() => {});
    expect(u.onUnauth).toHaveBeenCalledWith('SESSION_EXPIRED');
  });

  it('handles 204 and encodes emoji in reaction paths', async () => {
    const { a, calls } = api(() => new Response(null, { status: 204 }));
    await expect(a.messages.react('m1', '👍')).resolves.toBeUndefined();
    expect(calls[0].url).toContain('/messages/m1/reactions/%F0%9F%91%8D');
  });

  it('serialises list query parameters and drops empty ones', async () => {
    const { a, calls } = api(() => json(200, { items: [], next_cursor: null, has_more: false }));
    await a.search.messages({ q: 'hello', in: ['a', 'b'], has_file: true, from: undefined });
    expect(calls[0].url).toBe('/api/v1/search/messages?q=hello&in=a&in=b&has_file=true');
  });
});
