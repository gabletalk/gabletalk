import { Api } from '@app/client-sdk';

let onUnauth: (code: string) => void = () => {};
export function setUnauthHandler(fn: (code: string) => void) { onUnauth = fn; }

/** The single REST client. Same-origin: the dev server proxies /api to the backend. */
export const api = new Api({ onUnauthenticated: (c) => onUnauth(c) });
