export interface ErrorBody {
  error?: { code?: string; message?: string; details?: Record<string, unknown> | null; request_id?: string };
}

/** Any error response from the API. Clients branch on `code`, never on `message`. */
export class ApiError extends Error {
  readonly name: string = 'ApiError';
  constructor(
    public readonly status: number,
    public readonly code: string,
    message: string,
    public readonly details: Record<string, unknown> | null = null,
    public readonly requestId: string | null = null,
  ) {
    super(message);
  }
  /** True for failures where re-sending the same request may succeed. */
  get retryable(): boolean {
    return this.status === 429 || this.status === 503 || this.status >= 500;
  }
  get retryAfterS(): number | null {
    const v = this.details?.retry_after_s;
    return typeof v === 'number' ? v : null;
  }
}
export class AuthError extends ApiError { readonly name = 'AuthError'; }          // 401
export class ForbiddenError extends ApiError { readonly name = 'ForbiddenError'; } // 403
export class NotFoundError extends ApiError { readonly name = 'NotFoundError'; }   // 404
export class ConflictError extends ApiError { readonly name = 'ConflictError'; }   // 409
export class ValidationError extends ApiError { readonly name = 'ValidationError'; } // 400
export class RateLimitError extends ApiError { readonly name = 'RateLimitError'; } // 429
export class ServerError extends ApiError { readonly name = 'ServerError'; }       // 5xx

/** fetch itself failed (offline, DNS, CORS...). Always retryable. */
export class NetworkError extends Error {
  readonly name = 'NetworkError';
  readonly retryable = true;
  constructor(cause?: unknown) {
    super('Network request failed');
    this.cause = cause;
  }
}

export function errorFromResponse(status: number, body: ErrorBody | null, headerRequestId: string | null): ApiError {
  const e = body?.error;
  const code = e?.code ?? (status === 401 ? 'UNAUTHENTICATED' : status === 403 ? 'FORBIDDEN' : status === 404 ? 'NOT_FOUND' : 'INTERNAL');
  const args = [status, code, e?.message ?? `HTTP ${status}`, e?.details ?? null, e?.request_id ?? headerRequestId] as const;
  if (status === 401) return new AuthError(...args);
  if (status === 403) return new ForbiddenError(...args);
  if (status === 404) return new NotFoundError(...args);
  if (status === 409 || status === 410) return new ConflictError(...args);
  if (status === 429) return new RateLimitError(...args);
  if (status >= 500) return new ServerError(...args);
  return new ValidationError(...args);
}

export function isApiError(e: unknown, code?: string): e is ApiError {
  return e instanceof ApiError && (code === undefined || e.code === code);
}

/** Network failures and 429/5xx are worth retrying; everything else needs user action. */
export function isRetryable(e: unknown): boolean {
  return e instanceof NetworkError || (e instanceof ApiError && e.retryable);
}
