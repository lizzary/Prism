import assert from 'node:assert/strict';
import test from 'node:test';
import { upload } from '../src/data/api/files.js';

test('uploads manifest indices into server-assigned slots, retrying only an interrupted body', async (t) => {
  const files = [
    new File(['x'], 'unsupported.txt', { lastModified: 0 }),
    new File(['a'], 'first.png', { type: 'image/png', lastModified: 1000 }),
    new File(['b'], 'second.png', { type: 'image/png', lastModified: 2000 }),
  ];
  const skipped = [{ name: files[0].name, reason: 'unsupported' }];
  const slots = [];
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    if (options.method === 'POST') {
      assert.equal(path, '/api/groups/my%20group/uploads');
      const body = JSON.parse(options.body);
      assert.equal(body.files.length, 3);
      assert.deepEqual(body.files[1], {
        name: 'first.png', size: 1, type: 'image/png', modifiedAt: '1970-01-01T00:00:01.000Z',
      });
      return Response.json({ taskId: 'upload1', accepted: [
        { index: 1, name: files[1].name, slot: 0 },
        { index: 2, name: files[2].name, slot: 1 },
      ], skipped });
    }
    assert.equal(options.method, 'PUT');
    slots.push([path, options.body]);
    if (slots.length === 1) return Response.json({ error: { code: 'invalid', field: 'size' } }, { status: 400 });
    return new Response(null, { status: 204 });
  });
  const report = await upload('my group', files, (manifest) => {
    assert.equal(slots.length, 0);
    assert.deepEqual(manifest, { taskId: 'upload1', accepted: 2, skipped });
  });
  assert.deepEqual(slots, [
    ['/api/uploads/upload1/0', files[1]],
    ['/api/uploads/upload1/0', files[1]],
    ['/api/uploads/upload1/1', files[2]],
  ]);
  assert.deepEqual(report.failed, []);
});
