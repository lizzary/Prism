import { action } from './http.js';
import { events, liveStore } from './realtime.js';
import { tasks } from './transfers.js';
import { settings } from './access.js';
import { failedStep, gpuSetup, gpuTasks, preferredDevice } from '../domain/gpu.js';

/**
 * The NVIDIA runtime of this installation (shared by all its galleries), live on the `gpuInference` topic:
 * { known, checked, checkedAt, available,
 *   devices: [{ id, name, ordinal, cuda, compute, memory, runtime, download }]   (usable, from the latest check)
 *   rejected: [{ ordinal, name, compute, memory, problem, detail }]               (found, but can't run the models)
 *   problem, detail                       why no card can be used: platform | driver | devices | driverOld | cuda |
 *                                         cudaOld | cudnn | toolkit | compute | device ('' when one can)
 *   environment: { driver, cuda, cudnn }  what the check found of NVIDIA's software: the CUDA version the driver
 *                                         supports, the CUDA majors installed, the CUDA major cuDNN 9 is built for
 *   installed, deviceId, installation: { deviceId, name, cuda, runtime, bytes } | null, taskId }
 * Checking, installing, downloading again and removing are tasks (gpu-check, gpu-install, gpu-redownload,
 * gpu-remove); their progress is in the task list, in bytes.
 */
const NO_ENVIRONMENT = { driver: '', cuda: [], cudnn: 0 };
const INITIAL = {
  known: false, checked: false, checkedAt: null, available: false, devices: [], rejected: [], problem: '', detail: '',
  environment: NO_ENVIRONMENT, installed: false, deviceId: '', installation: null, taskId: '',
};
const status = liveStore('gpuInference', '/api/gpu-inference', INITIAL, (value) => ({
  ...INITIAL, ...value, devices: value.devices ?? [], rejected: value.rejected ?? [],
  environment: { ...NO_ENVIRONMENT, ...value.environment, cuda: value.environment?.cuda ?? [] }, known: true,
}));

// The GPU tasks of the task list. Other tasks report progress often; keep the same object while these don't change.
let tasksKey = '', tasksValue = { active: null, last: null };
const fields = (t) => t && [t.id, t.state, t.stage, t.processed, t.total, t.error?.code].join(':');
function currentTasks() {
  const next = gpuTasks(tasks.getSnapshot());
  const key = fields(next.active) + '|' + fields(next.last);
  if (key !== tasksKey) { tasksKey = key; tasksValue = next; }
  return tasksValue;
}

// Tasks started from this browser: when they finish, the gallery's own switch follows — a first installation made
// here turns GPU acceleration on, and a removal made here turns it off (downloading again leaves the switch as the
// user set it) — and whoever started them hears how it went.
const mine = new Map();
async function settle() {
  for (const task of tasks.getSnapshot()) {
    const own = mine.get(task.id);
    if (!own || task.state === 'running' || task.state === 'queued') continue;
    mine.delete(task.id);
    const done = task.state === 'done';
    const on = settings.getSnapshot().gpu;
    let turned = null;
    if (done && own.kind === 'install' && task.result?.installed && !on) turned = 'on';
    if (done && own.kind === 'remove' && on) turned = 'off';
    if (turned) await settings.update({ gpu: turned === 'on' });
    own.onSettled?.({ state: task.state, code: task.error?.code ?? null, step: failedStep(task), result: task.result, turned });
  }
}
tasks.subscribe(() => { if (mine.size) void settle(); });
events.subscribe((topic) => { if (topic === 'sessionEnd' || topic === 'reset') mine.clear(); });

async function start(kind, { deviceId, onSettled } = {}) {
  const result = kind === 'remove'
    ? await action('gpu-inference', 'DELETE')
    : await action('gpu-inference/' + kind, 'POST', deviceId ? { deviceId } : undefined);
  if (result.ok) {
    mine.set(result.taskId, { kind, onSettled });
    // a quick task may have finished before its receipt arrived
    void settle();
  }
  return result;
}

export const gpu = {
  subscribe: status.subscribe,
  getSnapshot: status.getSnapshot,
  /** The GPU task under way and the last one to finish: { active, last } (same object until either changes). */
  tasks: { subscribe: tasks.subscribe, getSnapshot: currentTasks },
  setup: gpuSetup,
  preferredDevice,
  /** What a failed GPU task was doing (check · remove · preparing · downloading · verifying). */
  step: failedStep,
  /** Look for usable NVIDIA cards. → { ok, taskId } */
  check: (opts) => start('check', opts),
  /** Download the runtime for a checked card and test it there. onSettled({ state, code, step, result, turned }) */
  install: (deviceId, opts) => start('install', { ...opts, deviceId }),
  /** Delete the runtime, then download it again (for the installed card, or another checked one). */
  redownload: (deviceId, opts) => start('redownload', { ...opts, deviceId }),
  remove: (opts) => start('remove', opts),
  cancel: (taskId) => action('tasks/' + encodeURIComponent(taskId) + '/cancel'),
};
