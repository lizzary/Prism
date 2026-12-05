import assert from 'node:assert/strict';
import test from 'node:test';
import { indexing, models, reindex, reminders } from '../src/data/api/indexing.js';
import { invalidate } from '../src/data/api/realtime.js';

test('a selected index state supersedes the default needs filter and preserves file revisions', async t => {
  t.mock.method(globalThis, 'fetch', path => {
    const url = new URL(path, 'http://localhost');
    assert.equal(url.pathname, '/api/index/files');
    assert.deepEqual(Object.fromEntries(url.searchParams), {
      group: 'g/a', show: 'all', kind: 'metadata', state: 'done', q: 'moon',
    });
    return Response.json({
      columns: ['v', 'metadata', 'embedding', 'tagging', 'needed', 'lastAt', 'id', 'groupId'],
      rows: [[3, 'done', 'off', 'off', [], '2026-12-01', 'f', 'g/a']],
    });
  });
  const { rows } = await indexing.files({ groupId: 'g/a', show: 'needs', kind: 'metadata', state: 'done', text: 'moon' });
  assert.deepEqual(rows, [{
    id: 'f', groupId: 'g/a', v: 3, states: { tagging: 'off', embedding: 'off', metadata: 'done' },
    needs: [], at: '2026-12-01',
  }]);
});

test('a stale reminder has no undo payload and reindex reports only files accepted by the server', async t => {
  t.mock.method(globalThis, 'fetch', (path, { body, method }) => {
    assert.equal(method, 'POST');
    if (path === '/api/index/reminder/expired/dismiss') {
      assert.deepEqual(JSON.parse(body), { mute: true });
      return Response.json({ error: { code: 'notFound' } }, { status: 404 });
    }
    assert.equal(path, '/api/files/reindex');
    assert.deepEqual(JSON.parse(body), { ids: ['f', 'removed'], kinds: ['metadata'] });
    return Response.json({ taskId: 't', fileCount: 1 });
  });
  const dismissed = await reminders.dismiss('expired', { mute: true });
  assert.equal(dismissed.error, 'notFound');
  assert.equal(dismissed.was, undefined);
  assert.equal((await reindex(['f', 'removed'], ['metadata'])).files, 1);
});

test('index and model stores carry live queue, scope and source availability from the server', () => {
  invalidate('models', { list: [{ id: 'x', state: 'missing', reason: 'noSource' }], gpu: null });
  assert.equal(models.getSnapshot().list[0].reason, 'noSource');
  invalidate('index', {
    needed: 4, waiting: 2, queued: 3, lastAt: null, kinds: {},
    running: { id: 't', fileCount: 2, kinds: ['metadata'], groups: [{ name: 'Photos' }] },
    groups: [{ id: 'g', needed: 4 }],
  });
  const o = indexing.getSnapshot();
  assert.equal(o.tasks, 4);
  assert.equal(o.groups[0].needs, 4);
  assert.deepEqual(o.active.groups, ['Photos']);
  assert.equal(o.active.files, 2);
  invalidate('sessionEnd');
  assert.equal(indexing.getSnapshot().active, null);
  assert.deepEqual(models.getSnapshot().list, []);
});
