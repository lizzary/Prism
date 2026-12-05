import { request } from './http.js';

const filePath = (id) => `/api/files/${encodeURIComponent(id)}`;
const post = (path, body) => request(path, { method: 'POST', body });

function fileDetail(raw) {
  const { group, activeConfig, colorGroup, size, createdAt, importedAt, tags, note, comfy, cover, ...file } = raw;
  return {
    file, group, size, createdAt, importedAt, note,
    config: activeConfig && { id: activeConfig.id, name: activeConfig.name, colors: activeConfig.colorGroups },
    color: colorGroup,
    tags: tags.map(({ name, ...tag }) => ({ ...tag, label: name })),
    comfy: comfy && { ...comfy, positive: comfy.positive ?? '' },
    cover: cover && { index: cover.index, count: cover.total, auto: cover.auto },
  };
}

export const tagIndex = () => request('/api/tags');

export const fileOperations = {
  detail: (id) => request(filePath(id)).then(fileDetail),

  update(id, { color, ...patch }) {
    if (color !== undefined) patch.colorGroupId = color;
    return request(filePath(id), { method: 'PATCH', body: patch }).then(fileDetail);
  },

  async summary(ids) {
    const { tags, notes } = await post('/api/files/summary', { ids });
    return {
      total: new Set(ids).size,
      tags: tags.map(({ name, fileIds, ...tag }) => ({ ...tag, label: name, ids: fileIds })),
      notes: { written: notes.count, distinct: notes.distinct, common: notes.common },
    };
  },

  async editTags(ids, change) {
    const result = await post('/api/files/tags', { ids, ...change });
    return { ok: true, changed: result.ids };
  },

  async setNotes(notes) {
    const previous = await request('/api/files/notes', { method: 'PUT', body: notes });
    return { ok: true, previous };
  },

  async remove(ids) {
    const { deleted } = await post('/api/files/delete', { ids });
    return { ok: true, count: deleted };
  },

  async restore(ids) {
    const { restored } = await post('/api/files/restore', { ids });
    return { ok: true, count: restored };
  },

  viewed: (id) => post(`${filePath(id)}/viewed`).catch(() => {}),
};

async function sendSlot(path, file) {
  const options = { method: 'PUT', body: file };
  try {
    await request(path, options);
  } catch (err) {
    // A truncated body leaves this exact slot open. Resend the same File
    // without creating another task or buffering its contents in memory.
    if (!(err instanceof TypeError) && !(err.code === 'invalid' && ['body', 'size'].includes(err.field))) throw err;
    await request(path, options);
  }
}

export async function upload(groupId, list, onManifest) {
  const files = Array.from(list);
  const manifest = await post(`/api/groups/${encodeURIComponent(groupId)}/uploads`, {
    files: files.map(({ name, size, type, lastModified }) => ({
      name, size, type, modifiedAt: new Date(lastModified).toISOString(),
    })),
  });
  const { accepted, skipped, taskId } = manifest;
  onManifest?.({ accepted: accepted.length, skipped, taskId });

  // Receipts reference the original manifest by index. Upload in that order so
  // two files with the same name follow the gallery's conflict policy in order.
  const failed = [];
  for (const { index, name, slot } of accepted) {
    const path = `/api/uploads/${encodeURIComponent(taskId)}/${slot}`;
    try {
      await sendSlot(path, files[index]);
    } catch (err) {
      if (err.code === 'unauthorized' || err.code === 'libraryUnavailable' || err.code === 'switching') throw err;
      failed.push({ name, reason: err.code ?? 'interrupted' });
      if (err.code === 'diskFull' || err.code === 'notFound' || err.field === 'taskId') break;
    }
  }
  return { ok: failed.length === 0, accepted: accepted.length, skipped, failed, taskId };
}
