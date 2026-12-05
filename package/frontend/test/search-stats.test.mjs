import assert from 'node:assert/strict';
import test from 'node:test';
import { search, tags } from '../src/data/api/search.js';
import { stats } from '../src/data/api/stats.js';
import { startPresenceClock } from '../src/bridge/presence.js';

test('query images use a raw body and server preview; gallery references stay local', async (t) => {
  const picked = new File(['picture'], '猫 & sky.png');
  const signal = new AbortController().signal;
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (path, opts) => {
    calls.push(path);
    const url = new URL(path, 'http://localhost');
    if (url.pathname === '/api/search/images') {
      assert.equal(url.searchParams.get('name'), picked.name);
      assert.equal(opts.body, picked);
      assert.equal(opts.signal, signal);
      return Response.json({ token: 'q_123', preview: '/api/search/images/q_123', name: picked.name });
    }
    assert.deepEqual(JSON.parse(opts.body), { text: '', domains: { similar: true }, image: 'q_123' });
    return Response.json({ total: 0, terms: [], groups: [], colorGroups: [], files: [] });
  });
  const image = await search.queryImage(picked, signal);
  assert.deepEqual(image, { token: 'q_123', url: '/api/search/images/q_123', name: picked.name });
  await search.query({ text: '', domains: { similar: true }, image: image.token });
  const local = await search.queryImage({ id: 'f42', name: 'existing', v: 3 });
  assert.deepEqual(local, { token: 'f42', name: 'existing', url: '/media/f42/low?v=3' });
  const oversized = new Blob();
  Object.defineProperty(oversized, 'size', { value: 50 * 1024 * 1024 + 1 });
  await assert.rejects(search.queryImage(oversized), { code: 'invalid', field: 'size' });
  assert.equal(calls.length, 2);
});

test('tag sample keys survive browser URL normalization, including slashes and dot segments', async (t) => {
  const keys = ['星空/流星', '# +?', '.', '..'];
  const received = [];
  t.mock.method(globalThis, 'fetch', async (path) => {
    const url = new URL(path, 'http://localhost');
    const match = /^\/api\/tags\/([^/]+)\/samples$/.exec(url.pathname);
    received.push(decodeURIComponent(match[1]).trim());
    assert.equal(url.searchParams.get('n'), '6');
    return Response.json([]);
  });
  for (const key of keys) await tags.samples(key);
  assert.deepEqual(received, keys);
});

test('statistics sends the selected config, unassigned colour and all active file filters', async (t) => {
  t.mock.method(globalThis, 'fetch', async (path) => {
    const url = new URL(path, 'http://localhost');
    assert.equal(url.pathname, '/api/stats/files');
    assert.deepEqual(Object.fromEntries(url.searchParams), {
      group: 'g', config: 'cfg', color: '~none', bucket: 'b5', type: 'webm', q: '星 & sky', limit: '0',
    });
    return Response.json({ total: 2, bytes: 78, rows: [] });
  });
  const query = { groupId: 'g', configId: 'cfg', colorId: stats.NONE, bucket: 'b5', type: 'webm', text: '星 & sky', limit: 0 };
  assert.deepEqual(await stats.files(query), { total: 2, bytes: 78, rows: [] });
});

test('presence counts the visible fraction before hiding and resumes only from the next input after idle', (t) => {
  const win = new EventTarget();
  const doc = Object.assign(new EventTarget(), { visibilityState: 'visible' });
  globalThis.window = win;
  globalThis.document = doc;
  t.after(() => { delete globalThis.window; delete globalThis.document; });
  let now = 0;
  let beat;
  t.mock.method(performance, 'now', () => now);
  t.mock.method(globalThis, 'setInterval', (fn) => { beat = fn; return 7; });
  t.mock.method(globalThis, 'clearInterval', (id) => assert.equal(id, 7));
  const reports = [];
  const stop = startPresenceClock(seconds => reports.push(seconds));
  now = 21000;
  doc.visibilityState = 'hidden';
  doc.dispatchEvent(new Event('visibilitychange'));
  now = 420000;
  doc.visibilityState = 'visible';
  doc.dispatchEvent(new Event('visibilitychange'));
  now = 449000;
  win.dispatchEvent(new Event('pointerdown'));
  now = 480000;
  beat();
  stop();
  assert.deepEqual(reports, [21, 31]);
});
