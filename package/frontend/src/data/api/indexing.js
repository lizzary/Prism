import { action, get, request } from './http.js';
import { expandTable } from './compact.js';
import { liveStore } from './realtime.js';
import { AGE_REMIND_EVERY_H, INDEX_KINDS, RULE_LIMITS, nextReminderAt, remindStep } from '../domain/indexing.js';

const modelPath = id => 'models/' + encodeURIComponent(id);
export const models = {
  ...liveStore('models', '/api/models', { gpu: null, list: [] }),
  download: id => action(modelPath(id) + '/download'),
  redownload: id => action(modelPath(id) + '/redownload'),
  use: id => action(modelPath(id) + '/use', 'PUT'),
  cancel: id => action('tasks/' + encodeURIComponent(id) + '/cancel'),
};

function overview({ needed, lastAt, running, queued, groups, ...counts }) {
  return {
    ...counts, needs: needed, lastIndexedAt: lastAt, tasks: queued + Number(!!running),
    active: running && {
      ...running, files: running.fileCount, kinds: running.kinds ?? [], groups: (running.groups ?? []).map(g => g.name),
    },
    groups: groups.map(({ needed: needs, ...group }) => ({ ...group, needs })),
  };
}

const initial = overview({
  total: 0, waiting: 0, needed: 0, queued: 0, lastAt: null, running: null, groups: [],
  kinds: Object.fromEntries(INDEX_KINDS.map(kind => [kind, {
    available: kind === 'metadata', model: null, done: 0, stale: 0, missing: 0, failed: 0, queued: 0,
  }])),
});

async function start(path, body) {
  const result = await action(path, 'POST', body);
  return result.ok ? { ...result, files: result.fileCount } : result;
}

export const reindex = (ids, kinds) => start('files/reindex', { ids, kinds });

export const indexing = {
  ...liveStore('index', '/api/index', initial, overview),
  KINDS: INDEX_KINDS,
  rules: { remindStep, nextReminderAt, ageEvery: AGE_REMIND_EVERY_H, limits: RULE_LIMITS },
  async files({ groupId, show = 'needs', kind, state, text } = {}) {
    // Selecting part of a ray replaces the ordinary needs/all filter, including when it selects completed files.
    const table = await get('index/files', {
      group: groupId, show: kind && state ? 'all' : show === 'needs' ? 'needed' : show,
      kind, state: state === 'needs' ? 'needed' : state, q: text,
    });
    const rows = expandTable(table).map(({ tagging, embedding, metadata, needed, lastAt, ...file }) => ({
      ...file, states: { tagging, embedding, metadata }, needs: needed, at: lastAt,
    }));
    return { rows };
  },
  waitingIn: async group => ({ ids: await get('index/waiting', { group }) }),
  needs: ids => request('/api/index/needs', { method: 'POST', body: { ids } }),
  indexWaiting: (opts = {}) => start('index/run', opts),
};

export const reminders = {
  ...liveStore('reminder', '/api/index/reminder', null),
  async dismiss(id, opts = {}) {
    const result = await action('index/reminder/' + encodeURIComponent(id) + '/dismiss', 'POST', opts);
    return result.ok ? { ok: true, was: { backlog: result.backlog, age: result.age } } : result;
  },
};
