import test from 'node:test';
import assert from 'node:assert/strict';

function installStorage(t, name, entries) {
  const data = new Map(entries);
  const read = new Set(), written = new Set();
  const descriptor = Object.getOwnPropertyDescriptor(globalThis, name);
  Object.defineProperty(globalThis, name, { configurable: true, value: {
    get length() { return data.size; },
    key: index => [...data.keys()][index] ?? null,
    getItem(key) { read.add(key); return data.get(key) ?? null; },
    setItem(key, value) { written.add(key); data.set(key, value); },
    removeItem: key => data.delete(key),
  } });
  t.after(() => {
    if (descriptor) Object.defineProperty(globalThis, name, descriptor);
    else delete globalThis[name];
    const firstPaintKeys = name === 'localStorage' ? ['prism.ui.lang', 'prism.ui.theme'] : [];
    assert.deepEqual([...read].sort(), firstPaintKeys);
    assert.deepEqual([...written], []);
  });
  return data;
}

test('access bootstrap, push ordering, optimistic settings and session revocation', async (t) => {
  const ui = [['prism.ui.theme', 'dark'], ['prism.ui.lang', 'zh-CN']];
  const local = installStorage(t, 'localStorage', [
    ...ui, ['prism.mock.config', '{}'], ['prism.mock.db:D:/Gallery', '{}'], ['other.app', 'kept'],
  ]);
  const tab = installStorage(t, 'sessionStorage', [['prism.mock.session', '1'], ['other.session', 'kept']]);
  const { access, settings, startAccess } = await import('../src/data/api/access.js');
  const { invalidate } = await import('../src/data/api/realtime.js');
  const { request } = await import('../src/data/api/http.js');
  let locked = true;
  let prefs = { language: 'en', theme: null, dbPath: '/gallery' };
  let completeRead, completeWrite, lateResponse, failWrite = false;
  let gatedRead = false;
  const streams = [];
  const calls = [];
  class Stream {
    static CLOSED = 2;
    constructor() { streams.push(this); this.readyState = 1; }
    addEventListener() {}
    close() { this.readyState = Stream.CLOSED; }
  }
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    calls.push([options.method, path]);
    if (path === '/api/home') {
      await new Promise(resolve => { lateResponse = resolve; });
      return Response.json({ error: { code: 'unauthorized' } }, { status: 401 });
    }
    if (path === '/api/access') return Response.json({ locked });
    if (path === '/api/info') return Response.json({ version: 'test', library: { available: true } });
    if (path === '/api/session') {
      if (options.method === 'POST') {
        const { password } = JSON.parse(options.body);
        if (password === 'limited') return Response.json({ error: { code: 'rateLimited', retryIn: 30 } }, { status: 429 });
        if (password !== 'valid') return Response.json({ error: { code: 'wrongPassword' } }, { status: 401 });
      }
      locked = options.method === 'DELETE';
      return new Response(null, { status: 204 });
    }
    assert.equal(path, '/api/settings');
    if (options.method === 'PATCH') {
      await new Promise(resolve => { completeWrite = resolve; });
      if (failWrite) return Response.json({ error: { code: 'invalid' } }, { status: 400 });
      prefs = { ...prefs, ...JSON.parse(options.body) };
    } else if (gatedRead) {
      await new Promise(resolve => { completeRead = resolve; });
    }
    return Response.json(prefs);
  });
  const original = globalThis.EventSource;
  globalThis.EventSource = Stream;
  t.after(() => { globalThis.EventSource = original; });
  await startAccess();
  assert.deepEqual([...local], [...ui, ['other.app', 'kept']]);
  assert.deepEqual([...tab], [['other.session', 'kept']]);
  assert.deepEqual(calls, [['GET', '/api/access']]);
  assert.equal(access.getSnapshot().locked, true);
  assert.equal((await access.login('invalid')).error, 'wrongPassword');
  const rejected = await access.login('limited');
  assert.equal(rejected.error, 'rateLimited');
  assert.equal(rejected.retryIn, 30);
  assert.equal(streams.length, 0);

  gatedRead = true;
  const login = access.login('valid');
  await new Promise(resolve => setImmediate(resolve));
  invalidate('settings', { ...prefs, language: 'zh-CN' });
  completeRead();
  assert.equal((await login).ok, true);
  assert.equal(settings.getSnapshot().language, 'zh-CN');
  assert.equal(streams.length, 1);
  gatedRead = false;

  const save = settings.update({ theme: 'dark' });
  assert.equal(settings.getSnapshot().theme, 'dark');
  await new Promise(resolve => setImmediate(resolve));
  completeWrite();
  assert.equal((await save).ok, true);
  failWrite = true;
  const fail = settings.update({ theme: 'light' });
  assert.equal(settings.getSnapshot().theme, 'light');
  await new Promise(resolve => setImmediate(resolve));
  completeWrite();
  assert.equal((await fail).ok, false);
  assert.equal(settings.getSnapshot().theme, 'dark');
  const oldRead = request('/api/home');
  locked = true;
  invalidate('access', { locked: true });
  assert.equal(access.getSnapshot().locked, true);
  assert.equal(settings.getSnapshot().dbPath, undefined);
  assert.equal(streams[0].readyState, Stream.CLOSED);
  assert.equal((await access.login('valid')).ok, true);
  lateResponse();
  await assert.rejects(oldRead, { name: 'AbortError' });
  assert.equal(access.getSnapshot().locked, false);
});
