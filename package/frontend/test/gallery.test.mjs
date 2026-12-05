import assert from 'node:assert/strict';
import test from 'node:test';
import { groupPage } from '../src/data/api/gallery.js';

test('saving color configurations sends entered names and propagates name validation errors', async t => {
  const received = [];
  t.mock.method(globalThis, 'fetch', async (path, { method, body }) => {
    assert.equal(path, '/api/groups/g/color-configs');
    assert.equal(method, 'PUT');
    received.push(JSON.parse(body));
    return Response.json({ error: { code: 'invalid', field: 'name' } }, { status: 400 });
  });
  for (const [configName, colorName] of [['', 'Amber'], [' Palette ', '  ']]) {
    const color = { id: 'cg', name: colorName, color: '#eeb955' };
    const config = { id: 'cc', name: configName, groups: [color] };
    await assert.rejects(groupPage.saveColorConfigs('g', { configs: [config], activeConfigId: 'cc' }),
      { code: 'invalid', field: 'name' });
    assert.deepEqual(received.at(-1), {
      configs: [{ id: 'cc', name: configName, colorGroups: [color] }], activeConfigId: 'cc',
    });
  }
});
