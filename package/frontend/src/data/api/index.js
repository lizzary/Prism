import { request } from './http.js';
import { liveStore } from './realtime.js';
import { expandTable } from './compact.js';
import { groupPage as group, media } from './gallery.js';
import { fileOperations, upload, tagIndex } from './files.js';
import * as arrange from '../domain/arrange.js';
import * as ordering from '../domain/colorOrder.js';
import { autoCovers, coverEdits, MAX_COVERS } from '../domain/covers.js';
import { stripIllegal, validateTemplate } from '../domain/filename.js';
import { INDEX_KINDS, RULE_LIMITS, AGE_REMIND_EVERY_H, remindStep, nextReminderAt } from '../domain/indexing.js';
import {
  STORAGE_PARTS, SIZE_BUCKETS, FILE_TYPES, OTHER_TYPE, ACTIVITY_METRICS, ACTIVITY_RANGES, DEFAULT_RANGE,
  typeOf, dayOf, addDays, daysBetween, weekdayOf, streaks, movingAverage, metricOf, usedOn,
} from '../domain/stats.js';

export { events } from './realtime.js';
export { FILE_KINDS } from '../domain/files.js';
export { library, homeView, media } from './gallery.js';
export { access, settings, folders, startAccess, mcpRemote as mcp } from './access.js';
export const groupPage = { ...group, upload };
export const browsing = arrange;
export const colorOrder = ordering;
export const covers = { ...coverEdits, auto: autoCovers, MAX: MAX_COVERS };

const idPath = encodeURIComponent;
function get(path, params = {}) {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value != null && value !== '') query.set(key, value);
  }
  return request('/api/' + path + (query.size ? '?' + query : ''));
}

// Action consumers use {ok, error} for expected failures. Read failures propagate
// to the bridge so an unsuccessful load cannot enter a page cache as data.
async function action(path, method = 'POST', body) {
  try {
    return { ok: true, ...await request('/api/' + path, { method, body }) };
  } catch (error) {
    return { ok: false, error: error.code ?? 'network' };
  }
}

export const files = {
  ...fileOperations,
  async reindex(ids, kinds) {
    const r = await action('files/reindex', 'POST', { ids, kinds });
    return { ...r, files: r.fileCount };
  },
  async download(ids) {
    const r = await action('downloads', 'POST', { ids });
    return r.url ? { ok: true, file: { url: r.url, name: r.name } } : { ...r, count: r.files };
  },
};

export const search = {
  capabilities: () => get('search/capabilities'),
  query: input => request('/api/search', { method: 'POST', body: input }),
  async queryImage(source) {
    if (!(source instanceof Blob)) return { token: source.id, url: media.url(source, 'low'), name: source.name };
    const r = await request('/api/search/images?name=' + encodeURIComponent(source.name ?? ''), { method: 'POST', body: source });
    return { token: r.token, url: r.preview, name: r.name };
  },
};

export const tags = {
  index: tagIndex,
  samples: (key, n = 6) => get('tags/' + idPath(key) + '/samples', { n }),
};

const cancel = id => action('tasks/' + idPath(id) + '/cancel');
export const tasks = {
  ...liveStore('tasks', '/api/tasks', [], list => list.map(task => {
    const result = task.type === 'snapshot-export' && task.result?.path
      ? { ...task.result, file: task.result.path } : task.result;
    return { ...task, groups: task.groups ?? [], kinds: task.kinds ?? [], result };
  })),
  clearHistory: () => action('tasks/history', 'DELETE'),
  cancel,
};

export const models = {
  ...liveStore('models', '/api/models', { gpu: null, list: [] }),
  download: id => action('models/' + idPath(id) + '/download'),
  redownload: id => action('models/' + idPath(id) + '/redownload'),
  use: id => action('models/' + idPath(id) + '/use', 'PUT'),
  cancel,
};

function overview(value) {
  const running = value.running;
  return {
    ...value, needs: value.needed, lastIndexedAt: value.lastAt, tasks: value.queued + Number(!!running),
    active: running && { ...running, files: running.fileCount, groups: (running.groups ?? []).map(g => g.name) },
    groups: (value.groups ?? []).map(g => ({ ...g, needs: g.needed })),
  };
}
const emptyIndex = overview({
  total: 0, waiting: 0, needed: 0, queued: 0, lastAt: null, running: null, groups: [],
  kinds: Object.fromEntries(INDEX_KINDS.map(k => [k, { available: false, model: null, done: 0, stale: 0, missing: 0, failed: 0, queued: 0 }])),
});
export const indexing = {
  ...liveStore('index', '/api/index', emptyIndex, overview),
  KINDS: INDEX_KINDS,
  rules: { remindStep, nextReminderAt, ageEvery: AGE_REMIND_EVERY_H, limits: RULE_LIMITS },
  async files({ groupId, show, kind, state, text }) {
    const table = await get('index/files', {
      group: groupId, show: show === 'needs' ? 'needed' : show, kind,
      state: state === 'needs' ? 'needed' : state, q: text,
    });
    return { rows: expandTable(table).map(({ tagging, embedding, metadata, needed, lastAt, ...file }) => ({
      ...file, states: { tagging, embedding, metadata }, needs: needed, at: lastAt,
    })) };
  },
  waitingIn: async group => ({ ids: await get('index/waiting', { group }) }),
  needs: ids => request('/api/index/needs', { method: 'POST', body: { ids } }),
  async indexWaiting(opts) {
    const r = await action('index/run', 'POST', opts ?? {});
    return { ...r, files: r.fileCount };
  },
};

export const reminders = {
  ...liveStore('reminder', '/api/index/reminder', null),
  async dismiss(id, opts) {
    const result = await action('index/reminder/' + idPath(id) + '/dismiss', 'POST', opts ?? {});
    return { ...result, was: { backlog: result.backlog, age: result.age } };
  },
};

const exportScope = scope => idPath(scope.replace(/^group:/, ''));
export const exporter = {
  options: ({ scope, groupIds }) => get('export/options', { scope, groups: groupIds?.join(',') }),
  catalog: () => get('export/keys'),
  preview: (config, opts) => request('/api/export/preview', { method: 'POST', body: { config, ...opts } }),
  start: config => action('export', 'POST', { config }),
  lastConfig: scope => get('export/last/' + exportScope(scope)),
  saveConfig: (scope, config) => action('export/last/' + exportScope(scope), 'PUT', config),
  namePreview: template => request('/api/export/name-preview', { method: 'POST', body: { template } }),
  filterText: stripIllegal,
  validate: validateTemplate,
};

function statsParams({ groupId, configId, colorId, text, bucket, type, limit } = {}) {
  return { group: groupId, config: configId, color: colorId, q: text, bucket, type, limit };
}
export const stats = {
  PARTS: STORAGE_PARTS, BUCKETS: SIZE_BUCKETS, TYPES: [...FILE_TYPES, OTHER_TYPE], METRICS: ACTIVITY_METRICS,
  RANGES: ACTIVITY_RANGES, DEFAULT_RANGE, NONE: arrange.NONE,
  rules: { typeOf, dayOf, addDays, daysBetween, weekdayOf, streaks, movingAverage, metricOf, usedOn },
  storage: () => get('stats/storage'),
  scope: scope => get('stats/scope', statsParams(scope)),
  files: scope => get('stats/files', statsParams(scope)),
  activity: () => get('stats/activity'),
  day: day => get('stats/days/' + idPath(day)),
  present: seconds => action('stats/presence', 'POST', { seconds: Math.round(seconds) }),
};

const snapshot = id => 'snapshots/' + idPath(id);
export const backup = {
  overview: () => get('snapshots'),
  changes: id => get(snapshot(id) + '/changes'),
  create: (name, groupIds) => action('snapshots', 'POST', { name: name ?? '', groupIds }),
  load: (id, opts) => action(snapshot(id) + '/load', 'POST', opts ?? {}),
  remove: id => action(snapshot(id), 'DELETE'),
  restore: id => action(snapshot(id) + '/restore'),
  exportTo: input => action('snapshots/export', 'POST', input),
  inspect: path => action('snapshots/inspect', 'POST', { path }),
  importFrom: path => action('snapshots/import', 'POST', { path }),
};
