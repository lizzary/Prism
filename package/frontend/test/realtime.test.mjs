import assert from 'node:assert/strict';
import test from 'node:test';
import { connectEvents, disconnectEvents, events, invalidate, liveStore } from '../src/data/api/realtime.js';
import { request } from '../src/data/api/http.js';

test('late reset reads cannot overwrite newer SSE values or revive a locked session', async t => {
  const pending = [];
  t.mock.method(globalThis, 'fetch', () => new Promise(resolve => pending.push(resolve)));
  const store = liveStore('tasks', '/api/tasks', []);
  invalidate('reset');
  invalidate('tasks', [{ id: 'new' }]);
  pending.shift()(Response.json([{ id: 'old' }]));
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(store.getSnapshot(), [{ id: 'new' }]);
  invalidate('reconnect');
  invalidate('sessionEnd');
  pending.shift()(Response.json([{ id: 'private' }]));
  await new Promise(resolve => setImmediate(resolve));
  assert.deepEqual(store.getSnapshot(), []);
});

test('named SSE events, automatic reconnect and obsolete stream callbacks', t => {
  class Source extends EventTarget {
    static CLOSED = 2;
    static instances = [];
    constructor(path) { super(); this.path = path; this.readyState = 1; Source.instances.push(this); }
    close() { this.readyState = Source.CLOSED; }
  }
  const original = globalThis.EventSource;
  globalThis.EventSource = Source;
  t.after(() => { disconnectEvents(); globalThis.EventSource = original; });
  const received = [];
  t.after(events.subscribe((name, value) => received.push([name, value])));
  connectEvents();
  connectEvents();
  assert.equal(Source.instances.length, 1);
  const [source] = Source.instances;
  assert.equal(source.path, '/api/events');
  source.onopen();
  source.dispatchEvent(new MessageEvent('library', { data: '{"groupIds":["a"]}' }));
  source.onerror();
  source.onopen();
  disconnectEvents();
  source.dispatchEvent(new MessageEvent('access', { data: '{"locked":true}' }));
  assert.deepEqual(received, [['connected', undefined], ['library', { groupIds: ['a'] }], ['disconnected', undefined], ['reconnect', undefined]]);
});

test('reads retry during a gallery switch and a write never replays into the next gallery', async t => {
  const methods = [];
  t.mock.method(globalThis, 'fetch', (_path, { method }) => {
    methods.push(method);
    return methods.length === 2 ? Response.json({ version: 2 }) :
      Response.json({ error: { code: 'switching' } }, { status: 503 });
  });
  assert.deepEqual(await request('/api/home'), { version: 2 });
  await assert.rejects(request('/api/groups', { method: 'POST', body: { name: 'before' } }), { code: 'switching' });
  assert.deepEqual(methods, ['GET', 'GET', 'POST']);
});

test('a group polls its revision, reloads on reconnect and discards in-flight data on reset', async t => {
  const { feedOf } = await import('../src/bridge/feed.js');
  const { groupPage } = await import('../src/data/api/index.js');
  const oldDocument = globalThis.document;
  globalThis.document = new EventTarget();
  t.after(() => { globalThis.document = oldDocument; });
  const revisions = [];
  let releaseOld;
  t.mock.method(groupPage, 'load', async (_id, since) => {
    revisions.push(since);
    if (revisions.length === 4) await new Promise(resolve => { releaseOld = resolve; });
    return since == null ? { rev: 7, files: [], name: revisions.length === 5 ? 'new' : 'old' } : { unchanged: true };
  });
  const feed = feedOf('same-id');
  await feed.load();
  const unsubscribe = feed.subscribe(() => {});
  try {
    await feed.refresh();
    invalidate('reconnect');
    await new Promise(resolve => setImmediate(resolve));
    const inFlight = feed.refresh();
    invalidate('reset');
    const newFeed = feedOf('same-id');
    assert.equal((await newFeed.load()).name, 'new');
    releaseOld();
    await inFlight;
    assert.equal(newFeed.getSnapshot().data.name, 'new');
    assert.deepEqual(revisions, [undefined, 7, undefined, 7, undefined]);
  } finally {
    unsubscribe();
  }
});

test('a rejected cover edit rolls back its preview and reports the failed write', async t => {
  const { groupActions } = await import('../src/bridge/index.js');
  const { feedOf } = await import('../src/bridge/feed.js');
  const { groupPage } = await import('../src/data/api/index.js');
  const file = { id: 'f', kind: 'image' };
  t.mock.method(groupPage, 'load', async () => ({ group: { covers: [] }, files: [file], rev: 1 }));
  const response = Promise.withResolvers();
  t.mock.method(globalThis, 'fetch', (url, options) => {
    assert.equal(url, '/api/groups/cover-edit');
    assert.equal(options.method, 'PATCH');
    assert.deepEqual(JSON.parse(options.body), { covers: ['f'] });
    return response.promise;
  });
  const feed = feedOf('cover-edit');
  await feed.load();
  const { saved } = groupActions.addCover('cover-edit', file.id);
  assert.equal(feed.getSnapshot().data.group.cover.id, file.id);
  response.resolve(Response.json({ error: { code: 'conflict' } }, { status: 409 }));
  await assert.rejects(saved, { code: 'conflict' });
  assert.deepEqual(feed.getSnapshot().data.group.covers, []);
});

test('returning to automatic covers and deleting a cover use the gallery’s replacements', async t => {
  const { groupActions } = await import('../src/bridge/index.js');
  const { feedOf } = await import('../src/bridge/feed.js');
  const { groupPage, library, files } = await import('../src/data/api/index.js');
  const id = 'auto-covers';
  const first = { id: 'first', kind: 'image', size: 5 };
  const other = { id: 'other', kind: 'image', size: 4 };
  let items = [first, other], serverCovers = [first], auto = false;
  t.mock.method(groupPage, 'load', async () => ({
    files: items, group: { covers: serverCovers, cover: serverCovers[0] ?? null, coverAuto: auto, bytes: items.reduce((n, f) => n + f.size, 0), videoCount: 0 },
  }));
  const feed = feedOf(id);
  await feed.load();
  const edit = Promise.withResolvers();
  t.mock.method(library, 'updateGroup', (groupId, patch) => {
    assert.equal(groupId, id);
    assert.equal(patch.coverFileIds, null);
    return edit.promise;
  });
  const { saved } = groupActions.removeCover(id, first.id);
  const covers = () => feed.getSnapshot().data.group.covers;
  assert.deepEqual(covers(), [first]);
  auto = true;
  serverCovers = [other];
  edit.resolve();
  await saved;
  assert.deepEqual(covers(), [other]);

  for (const target of [other, first]) {
    const deletion = Promise.withResolvers();
    t.mock.method(files, 'remove', () => deletion.promise);
    const deleting = groupActions.remove(id, [target.id]);
    assert.deepEqual(covers(), []);
    items = items.filter(f => f.id !== target.id);
    serverCovers = items;
    deletion.resolve({ count: 1 });
    await deleting;
    assert.deepEqual(covers(), serverCovers);
  }
});
