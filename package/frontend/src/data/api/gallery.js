import { request } from './http.js';
import { events } from './realtime.js';
import { expandTable } from './compact.js';
import { cleanView, QUALITY_LEVELS } from '../domain/arrange.js';
import { cleanBoard, PLAIN } from '../domain/board.js';

const group = (id) => `/api/groups/${encodeURIComponent(id)}`;
const colorConfig = (id) => `/api/color-configs/${encodeURIComponent(id)}`;
const colorGroup = (id) => `/api/color-groups/${encodeURIComponent(id)}`;
const put = (path, body) => request(path, { method: 'PUT', body });

// Preferences replace whole documents. Preserve the order of rapid saves, including saves across a page remount.
const saving = new Map();
export function saveDocument(path, body) {
  const generation = events.generation();
  const write = () => generation === events.generation() ? put(path, body) : undefined;
  const previous = saving.get(path);
  const next = previous ? previous.then(write, write) : write();
  saving.set(path, next);
  const clear = () => { if (saving.get(path) === next) saving.delete(path); };
  next.then(clear, clear);
  return next;
}

export async function readDocument(path) {
  // A sheet can reopen before its optimistic save has reached the server.
  const generation = events.generation();
  await saving.get(path)?.catch(() => {});
  if (generation !== events.generation()) throw new DOMException('Gallery changed', 'AbortError');
  return request(path);
}

function card({ palette, ...data }) {
  return { ...data, palette: palette && { name: palette.name, colors: palette.colorGroups } };
}

function config({ id, name, colorGroups }) {
  return { id, name, groups: colorGroups };
}

function configList({ configs, activeConfigId, fileCount, idMap }) {
  const counts = {};
  for (const cfg of configs) {
    for (const color of cfg.colorGroups) counts[color.id] = color.fileCount;
  }
  return { configs: configs.map(config), activeConfigId, counts, total: fileCount, idMap };
}

export const library = {
  async home() {
    const { groups, view, stats, lastViewed } = await request('/api/home');
    return {
      groups: groups.map(card),
      view: { naturalRatio: true, ...view },
      stats: { groups: stats.groupCount, files: stats.fileCount, bytes: stats.bytes, thisWeek: stats.recentCount },
      lastViewed: lastViewed && { ...lastViewed, index: lastViewed.position - 1 },
    };
  },
  groups: () => request('/api/groups'),
  async colorGroups() {
    const colors = await request('/api/color-groups');
    return colors.map(({ config, ...color }) => ({ ...color, config: config.name, configId: config.id }));
  },
  async groupPictures(id, cursor = 0, limit = 120) {
    const { files, autoCovers, nextCursor } = await request(`${group(id)}/pictures?cursor=${cursor}&limit=${limit}`);
    return { groupId: id, pictures: files, auto: autoCovers, nextCursor };
  },
  createGroup: (input) => request('/api/groups', { method: 'POST', body: input }).then(card),
  updateGroup: (id, { name, coverFileIds }) => request(group(id), {
    method: 'PATCH', body: { name, covers: coverFileIds },
  }).then(card),
  async deleteGroup(id) {
    const { deleted } = await request(group(id), { method: 'DELETE' });
    return { ok: true, files: deleted };
  },
  setGroupOrder: (ids) => saveDocument('/api/groups/order', { ids }),
  randomFile: (exclude) => request(exclude ? `/api/random?exclude=${encodeURIComponent(exclude)}` : '/api/random'),
  sampleFiles: (n = 8) => request(`/api/random/sample?n=${n}`).then((hits) => hits.map(({ file }) => file)),
};

export const homeView = { save: (view) => saveDocument('/api/home/view', view) };

export const groupPage = {
  async load(id, since) {
    let result;
    try {
      result = await request(`${group(id)}/page${since == null ? '' : `?since=${since}`}`);
    } catch (error) {
      if (error.code === 'notFound') return { group: null, files: [], configs: [], order: [] };
      throw error;
    }
    const rev = result.version;
    if (result.unchanged) return { rev, unchanged: true };
    const files = expandTable(result.files);
    // Files without a position keep the browser's "newest unplaced first" ordering.
    const order = files.filter((file) => file.position != null)
      .sort((a, b) => a.position - b.position).map((file) => file.id);
    return {
      rev, files, order, group: card(result.group),
      configs: result.configs.map(config), activeConfigId: result.activeConfigId,
      view: cleanView(result.view), board: cleanBoard(result.board),
    };
  },
  saveView: (id, view) => saveDocument(`${group(id)}/view`, cleanView(view)),
  saveBoard: (id, board) => saveDocument(`${group(id)}/board`, cleanBoard(board)),
  PLAIN_BOARD: PLAIN,
  find: (id, text) => request(`${group(id)}/find?q=${encodeURIComponent(text)}`),
  updateColorGroup: (_id, _configId, colorId, patch) => request(colorGroup(colorId), { method: 'PATCH', body: patch }),
  async createColorGroup(_id, configId, input, fileIds) {
    const color = await request(`${colorConfig(configId)}/color-groups`, {
      method: 'POST', body: { ...input, fileIds },
    });
    return { ok: true, colorGroup: color };
  },
  async removeColorGroup(_id, _configId, colorId) {
    const { name, color, index, fileIds } = await request(colorGroup(colorId), { method: 'DELETE' });
    return { ok: true, colorGroup: { id: colorId, name, color }, index, files: fileIds };
  },
  place: (id, change) => put(`${group(id)}/arrangement`, change),
  colorConfigs: (id) => request(`${group(id)}/color-configs`).then(configList),
  saveColorConfigs(id, { configs, activeConfigId }) {
    const items = configs.map(({ id, name, groups }) => ({
      id, name,
      colorGroups: groups.map(({ id, name, color }) => ({ id, name, color })),
    }));
    return put(`${group(id)}/color-configs`, { configs: items, activeConfigId }).then(configList);
  },
  reorderColorGroups: (_id, configId, order) => put(`${colorConfig(configId)}/order`, { colorGroupIds: order }),
  setActiveConfig: (id, configId) => put(`${group(id)}/active-config`, { configId }),
};

function fileUrl(ref, quality) {
  if (!ref?.id) return null;
  const version = ref.v ? `?v=${encodeURIComponent(ref.v)}` : '';
  return `/media/${encodeURIComponent(ref.id)}/${quality}${version}`;
}

export const media = {
  QUALITIES: QUALITY_LEVELS,
  url(ref, quality = 'original') {
    // Browsers cannot reliably decode TIFF. Its full-size display copy is a lossless PNG.
    const representation = quality === 'original' && ['tif', 'tiff'].includes(ref?.ext) ? 'display' : quality;
    const hash = ref?.contentHash || ref?.hash;
    if (hash) return `/media/h/${encodeURIComponent(hash)}/${representation}`;
    return fileUrl(ref, representation);
  },
  stream: (ref) => ref?.kind === 'video' ? fileUrl(ref, 'stream') : null,
};
