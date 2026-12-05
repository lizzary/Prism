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

// Why no card can run the models: the computer's NVIDIA software (the cards themselves are fine), or the cards.
const SOFTWARE = new Set(['driverOld', 'cuda', 'cudaOld', 'cudnn', 'toolkit']);
const CARD = new Set(['compute', 'device']);
const SUPPORTED = new Set([12, 13]);

/**
 * What the models need of NVIDIA's software, part by part, for a check that found NVIDIA cards none of which can be
 * used (null for any other outcome). The check stops at the first missing part; what it found of the others (the
 * driver's CUDA version, the CUDA libraries present, the CUDA cuDNN was built for) fills in the rest.
 * → { cause: 'software' | 'card', parts: [{ id: 'driver' | 'cuda' | 'cudnn', state, version }] }
 *   state: ok · missing · old · incomplete (cuDNN with files missing) · unsupported (cuDNN built for another CUDA)
 *   version: the driver's CUDA version · the CUDA major found or needed · the CUDA major cuDNN was built for
 */
export function nvidiaSoftware(status) {
  const { problem } = status;
  if (!SOFTWARE.has(problem) && !CARD.has(problem)) return null;
  const env = status.environment ?? { driver: '', cuda: [], cudnn: 0 };
  const target = SUPPORTED.has(env.cudnn) ? env.cudnn : null;    // the CUDA the found cuDNN goes with
  const driver = { id: 'driver', state: problem === 'driverOld' ? 'old' : 'ok', version: env.driver || null };
  const cudnn = {
    id: 'cudnn', version: env.cudnn || null,
    state: problem === 'toolkit' ? 'unsupported' : problem !== 'cudnn' ? 'ok' : env.cudnn ? 'incomplete' : 'missing',
  };
  // the check loads CUDA only after cuDNN (and the driver it needs): short of that, the libraries found tell
  const reached = CARD.has(problem) || problem === 'cuda' || problem === 'cudaOld' || (problem === 'cudnn' && !!env.cudnn);
  let cuda;
  if (problem === 'cuda') cuda = { state: 'missing', version: target };
  else if (problem === 'cudaOld') cuda = { state: 'old', version: target };
  else if (reached) cuda = { state: 'ok', version: target };
  else {
    const found = (env.cuda ?? []).filter((major) => !target || major === target);
    cuda = found.length ? { state: 'ok', version: found.join(' / ') } : { state: 'missing', version: target };
  }
  return { cause: CARD.has(problem) ? 'card' : 'software', parts: [driver, { id: 'cuda', ...cuda }, cudnn] };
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
 * `failure` is the last GPU task when it failed and nothing has started since; `software` explains an unavailable check
 * that found NVIDIA cards (see nvidiaSoftware); `broken` is GPU acceleration turned on for this gallery while it can't
 * run (no runtime, or the models in use report the GPU unavailable).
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
    // no card can run the models although NVIDIA cards were found: what of the software stands, and what is missing
    // (kept while the cards are checked again, until the new result arrives)
    software: phase === 'unavailable' || (phase === 'checking' && status.checked && !status.available) ? nvidiaSoftware(status) : null,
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
