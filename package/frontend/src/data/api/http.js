import { apiErrorMessage } from '../../i18n/apiErrors.js';

const errorListeners = new Set();
let sessionEpoch = 0;

// The response to an old cookie can arrive after a lock or a new sign-in.
// Drop it before delivering either data or a global authentication error.
export function advanceSession() { sessionEpoch++; }

export function onApiError(listener) {
  errorListeners.add(listener);
  return () => errorListeners.delete(listener);
}

export class ApiError extends Error {
  constructor(status, detail) {
    super(apiErrorMessage(status, detail, globalThis.document?.documentElement?.lang));
    const { message: serverMessage, ...fields } = detail ?? {};
    Object.assign(this, fields, { serverMessage, status, code: detail?.code ?? 'httpError' });
  }
}

// A switching response rejects the operation before the handler runs. Only replay
// reads automatically: a write intended for the old gallery must stay there.
export async function request(path, { method = 'GET', body, headers, ...options } = {}) {
  const epoch = sessionEpoch;
  const checkSession = () => {
    if (epoch !== sessionEpoch) throw new DOMException('Session changed', 'AbortError');
  };
  const outgoing = new Headers(headers);
  if (body != null && (Array.isArray(body) || Object.getPrototypeOf(body) === Object.prototype)) {
    outgoing.set('Content-Type', 'application/json');
    body = JSON.stringify(body);
  }
  for (let attempt = 0; ; attempt++) {
    checkSession();
    const response = await fetch(path, { ...options, method, headers: outgoing, body, credentials: 'same-origin' });
    checkSession();
    if (response.ok) {
      const value = response.status === 204 ? null : await response.json();
      checkSession();
      return value;
    }
    const envelope = await response.json().catch(() => null);
    checkSession();
    const error = new ApiError(response.status, envelope?.error);
    if (error.code === 'switching' && method === 'GET' && attempt < 5) {
      await new Promise(resolve => setTimeout(resolve, Math.min(250 * 2 ** attempt, 2000)));
      continue;
    }
    for (const listener of errorListeners) listener(error);
    throw error;
  }
}

export function get(path, params = {}) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value != null && value !== '') query.set(key, value);
  }
  return request('/api/' + path + (query.size ? '?' + query : ''));
}

// Action consumers use {ok, error} for expected failures. Read failures propagate
// to the bridge so an unsuccessful load cannot enter a page cache as data.
export async function action(path, method = 'POST', body) {
  try {
    return { ok: true, ...await request('/api/' + path, { method, body }) };
  } catch (error) {
    return { ok: false, error: error.code ?? 'network', message: error.message };
  }
}
