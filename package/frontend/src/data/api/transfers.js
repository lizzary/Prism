import { action, get, request } from './http.js';
import { events, liveStore } from './realtime.js';
import { readDocument, saveDocument } from './gallery.js';
import { stripIllegal, validateTemplate } from '../domain/filename.js';

const preferencePath = scope => '/api/export/last/' + encodeURIComponent(scope.replace(/^group:/, ''));
export const exporter = {
  options: ({ scope, groupIds }) => get('export/options', { scope, groups: groupIds?.join(',') }),
  catalog: () => get('export/keys'),
  preview: (config, { maxPerDir = 5 } = {}) => request('/api/export/preview', { method: 'POST', body: { config, maxPerDir } }),
  start: config => action('export', 'POST', { config }),
  lastConfig: scope => readDocument(preferencePath(scope)),
  saveConfig: (scope, config) => saveDocument(preferencePath(scope), config),
  namePreview: template => request('/api/export/name-preview', { method: 'POST', body: { template } }),
  filterText: stripIllegal,
  validate: validateTemplate,
};

export const tasks = {
  ...liveStore('tasks', '/api/tasks', []),
  clearHistory: () => action('tasks/history', 'DELETE'),
  cancel: id => action('tasks/' + encodeURIComponent(id) + '/cancel'),
};

// The task stream is shared by every browser, but only the tab holding
// this POST receipt owns the download. Keep watching across route changes.
const pendingDownloads = new Map();
function deliverDownloads() {
  if (!pendingDownloads.size) return;
  for (const task of tasks.getSnapshot()) {
    const deliver = pendingDownloads.get(task.id);
    if (!deliver || task.state === 'running' || task.state === 'queued') continue;
    pendingDownloads.delete(task.id);
    if (task.state === 'done' && task.result?.url) deliver(task.result.url, task.result.name);
  }
}
tasks.subscribe(deliverDownloads);
events.subscribe(topic => {
  if (topic === 'sessionEnd' || topic === 'reset') pendingDownloads.clear();
});

export async function download(ids, deliverArchive) {
  const generation = events.generation();
  const receipt = await action('downloads', 'POST', { ids });
  if (!receipt.ok) return receipt;
  if (events.generation() !== generation) return { ok: false, error: 'switching' };
  if (receipt.url) return { ok: true, file: { url: receipt.url, name: receipt.name } };
  if (deliverArchive) {
    pendingDownloads.set(receipt.taskId, deliverArchive);
    // A small ZIP may have finished before the POST returned.
    deliverDownloads();
  }
  return { ...receipt, count: receipt.files };
}
