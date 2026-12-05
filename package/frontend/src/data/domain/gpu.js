// GPU acceleration: where its setup stands, worked out from the runtime's status (shared by every gallery of the
// installation), the GPU tasks and this gallery's setting. Pure functions — data/api/gpu.js feeds them.

/** The task types of the GPU runtime, by the action that starts them. */
export const GPU_ACTIONS = ['check', 'install', 'redownload', 'remove'];
export const isGpuTask = (task) => task.type.startsWith('gpu-');
const actionOf = (task) => task.type.slice(4);
const live = (task) => task.state === 'running' || task.state === 'queued';

/** The GPU tasks of a task list (newest first, as the server orders history): the one under way, and the last one. */
export function gpuTasks(list) {
  let active = null, last = null;
  for (const task of list) {
    if (!isGpuTask(task)) continue;
    if (live(task)) { active ??= task; continue; }
    if (!last || (task.finishedAt ?? '') > (last.finishedAt ?? '')) last = task;
  }
  return { active, last };
}

/**
 * What a failed GPU task was doing: check · remove · preparing · downloading · verifying (the test run of a new
 * runtime on its card).
 */
export function failedStep(task) {
  const action = actionOf(task);
  if (action === 'check' || action === 'remove') return action;
  return task.stage === 'downloading' || task.stage === 'verifying' ? task.stage : 'preparing';
}

/**
 * The setup's phase and what it needs to show.
 *   unknown     — the status has not arrived yet
 *   idle        — nothing checked, nothing installed
 *   checking    — a check is under way
 *   unavailable — the check found no card that can run the models (status.problem says why)
 *   choose      — usable cards, nothing installed yet
 *   installing  — downloading (or downloading again) and testing the runtime
 *   removing    — the runtime is being deleted
 *   ready       — a runtime is installed (status.installation)
 * `failure` is the last GPU task when it failed and nothing has started since; `broken` is GPU acceleration turned on
 * for this gallery while it can't run (no runtime, or the models in use report the GPU unavailable).
 */
export function gpuSetup({ status, active, last, gpuOn, failing }) {
  const action = active ? actionOf(active) : null;
  let phase;
  if (!status.known) phase = 'unknown';
  else if (action === 'check') phase = 'checking';
  else if (action === 'remove') phase = 'removing';
  else if (action) phase = 'installing';
  else if (status.installed) phase = 'ready';
  else if (status.checked && status.available) phase = 'choose';
  else if (status.checked) phase = 'unavailable';
  else phase = 'idle';
  const failure = !active && last?.state === 'failed'
    ? { id: last.id, action: actionOf(last), step: failedStep(last), name: last.label ?? '', code: last.error?.code ?? 'internal' }
    : null;
  return {
    phase, action, task: active, failure,
    broken: !!gpuOn && status.known && !active && (!status.installed || !!failing),
    // the switch can be turned on once a runtime is installed; turning it off is always possible
    canTurnOn: status.installed,
  };
}

/**
 * The card offered first: the one installed, else the one chosen before (still among the usable), else the one with
 * the most memory (the first, for a tie).
 */
export function preferredDevice(devices, { installedId, chosenId } = {}) {
  const has = (id) => id && devices.some((d) => d.id === id);
  if (has(installedId)) return installedId;
  if (has(chosenId)) return chosenId;
  let best = null;
  for (const d of devices) if (!best || (d.memory ?? 0) > (best.memory ?? 0)) best = d;
  return best?.id ?? null;
}
