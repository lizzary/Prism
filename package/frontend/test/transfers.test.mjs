import assert from 'node:assert/strict';
import test from 'node:test';
import { download, exporter } from '../src/data/api/transfers.js';
import { invalidate } from '../src/data/api/realtime.js';

test('only this tab delivers its completed ZIP, exactly once, even if SSE beats the receipt', async t => {
  const saved = [];
  const save = (url, name) => saved.push([url, name]);
  const done = id => ({ id, type: 'download', state: 'done', result: { url: '/api/downloads/' + id, name: id + '.zip' } });
  let taskId = 'mine';
  t.mock.method(globalThis, 'fetch', async (path, { method, body }) => {
    assert.equal(path, '/api/downloads');
    assert.equal(method, 'POST');
    const { ids } = JSON.parse(body);
    if (ids.length === 1) return Response.json({ url: '/api/files/a/download', name: 'a.png' });
    return Response.json({ taskId, files: ids.length });
  });
  assert.deepEqual((await download(['a'], save)).file, { url: '/api/files/a/download', name: 'a.png' });
  invalidate('tasks', [done('mine'), done('another-tab')]);
  assert.equal((await download(['a', 'b'], save)).count, 2);
  invalidate('tasks', [done('mine')]);
  assert.deepEqual(saved, [['/api/downloads/mine', 'mine.zip']]);

  taskId = 'later';
  await download(['c', 'd'], save);
  invalidate('tasks', [{ ...done('later'), state: 'running' }]);
  invalidate('tasks', [done('later'), done('another-tab')]);
  assert.deepEqual(saved.at(-1), ['/api/downloads/later', 'later.zip']);

  taskId = 'canceled';
  await download(['a', 'c'], save);
  invalidate('tasks', [{ ...done(taskId), state: 'canceled' }]);
  taskId = 'locked';
  await download(['b', 'c'], save);
  invalidate('sessionEnd');
  invalidate('tasks', [done('canceled'), done('locked')]);
  assert.equal(saved.length, 2);
});

test('reopening a group export reads its last edit after outstanding writes', async t => {
  const visits = [];
  let settings;
  let release;
  t.mock.method(globalThis, 'fetch', async (path, { method, body }) => {
    assert.equal(path, '/api/export/last/g_1');
    visits.push(method);
    if (method === 'GET') return Response.json(settings);
    if (!settings) await new Promise(resolve => { release = resolve; });
    settings = JSON.parse(body);
    return new Response(null, { status: 204 });
  });
  const one = exporter.saveConfig('group:g_1', { outputDir: 'D:\\one' });
  const two = exporter.saveConfig('group:g_1', { outputDir: 'D:\\two' });
  const reopening = exporter.lastConfig('group:g_1');
  assert.deepEqual(visits, ['PUT']);
  release();
  await Promise.all([one, two]);
  assert.deepEqual(await reopening, { outputDir: 'D:\\two' });
  assert.deepEqual(visits, ['PUT', 'PUT', 'GET']);
});
