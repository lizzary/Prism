import { get, action } from './http.js';
import { events, invalidate } from './realtime.js';

// The initiating page already shows the load dialog. All other clients
// receive the same busy state, including a tab opened during a restore.
let serverLoading = false;
const localLoads = new Set();
const listeners = new Set();
function notify() { for (const fn of listeners) fn(); }
events.subscribe((topic, value) => {
  if (topic === 'snapshotLoading') serverLoading = value === true;
  else if (topic === 'sessionEnd') { serverLoading = false; localLoads.clear(); }
  else return;
  notify();
});

const snapshot = id => 'snapshots/' + encodeURIComponent(id);
export const backup = {
  subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); },
  getSnapshot: () => serverLoading && localLoads.size === 0,
  overview: () => get('snapshots'),
  changes: id => get(snapshot(id) + '/changes'),
  create: (name, groupIds) => action('snapshots', 'POST', { name: name ?? '', groupIds }),
  async load(id, opts) {
    const generation = events.generation();
    const load = action(snapshot(id) + '/load', 'POST', opts ?? {});
    localLoads.add(load);
    notify();
    try {
      const result = await load;
      if (result.ok && !events.connected() && generation === events.generation()) invalidate('reset');
      return result;
    }
    finally { localLoads.delete(load); notify(); }
  },
  remove: (id, last = false) => action(snapshot(id) + (last ? '' : '?preserveHistory=true'), 'DELETE'),
  restore: id => action(snapshot(id) + '/restore'),
  exportTo: input => action('snapshots/export', 'POST', input),
  inspect: path => action('snapshots/inspect', 'POST', { path }),
  importFrom: path => action('snapshots/import', 'POST', { path }),
};
