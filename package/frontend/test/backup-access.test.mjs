import test from 'node:test';
import assert from 'node:assert/strict';
import { backup } from '../src/data/api/backup.js';
import { mcpRemote } from '../src/data/api/access.js';
import { events, invalidate } from '../src/data/api/realtime.js';

test('snapshot loads distinguish the local dialog from a remote restore, including failure', async t => {
  let respond;
  t.mock.method(globalThis, 'fetch', (path, options) => {
    assert.equal(path, '/api/snapshots/s1/load');
    assert.deepEqual(JSON.parse(options.body), { saveFirst: true });
    return new Promise(resolve => { respond = resolve; });
  });
  const load = backup.load('s1', { saveFirst: true });
  invalidate('snapshotLoading', true);
  assert.equal(backup.getSnapshot(), false);
  respond(Response.json({ error: { code: 'busy' } }, { status: 409 }));
  assert.equal((await load).error, 'busy');
  assert.equal(backup.getSnapshot(), true);
  invalidate('snapshotLoading', false);
  assert.equal(backup.getSnapshot(), false);
  invalidate('snapshotLoading', true);
  invalidate('sessionEnd');
  assert.equal(backup.getSnapshot(), false);
});

test('ordinary snapshot removal preserves history until the last-snapshot warning is confirmed', async t => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (path, { method }) => {
    calls.push([method, path]);
    return path.endsWith('preserveHistory=true')
      ? Response.json({ error: { code: 'confirmLast' } }, { status: 409 })
      : Response.json({ cleared: true });
  });
  assert.equal((await backup.remove('s1')).error, 'confirmLast');
  assert.equal((await backup.remove('s1', true)).cleared, true);
  assert.deepEqual(calls, [['DELETE', '/api/snapshots/s1?preserveHistory=true'], ['DELETE', '/api/snapshots/s1']]);
});

test('MCP writes preserve the one-time response and refresh the key list during an SSE outage', async t => {
  const draft = { name: 'Reader', scope: { groupIds: [], future: true }, permissions: { file: { query: true } } };
  const key = { ...draft, id: 'k1', last4: '1234' };
  const issued = { key, secret: 'test-secret' };
  const invalidations = [];
  t.after(events.subscribe(topic => invalidations.push(topic)));
  t.mock.method(globalThis, 'fetch', async (path, { method, body }) => {
    if (method === 'POST' && path.endsWith('/regenerate')) return Response.json(issued);
    assert.deepEqual(JSON.parse(body), draft);
    return Response.json(method === 'PATCH' ? key : issued);
  });
  assert.deepEqual(await mcpRemote.create(draft), { ok: true, ...issued });
  assert.deepEqual(await mcpRemote.update(key.id, draft), { ok: true, key });
  assert.deepEqual(await mcpRemote.regenerate(key.id), { ok: true, ...issued });
  assert.deepEqual(invalidations, ['mcp', 'mcp', 'mcp']);
});
