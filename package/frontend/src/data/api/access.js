import { request, onApiError, advanceSession } from './http.js';
import { connectEvents, disconnectEvents, events, invalidate } from './realtime.js';

function store(initial) {
  let value = initial;
  const listeners = new Set();
  return {
    getSnapshot: () => value,
    subscribe(fn) { listeners.add(fn); return () => listeners.delete(fn); },
    set(next) { value = next; for (const fn of listeners) fn(); },
  };
}

// Until access and settings are known the gate shows the existing loading state.
const auth = store({ locked: null });
const updateAuth = (patch) => auth.set({ ...auth.getSnapshot(), ...patch });
const systemTheme = globalThis.matchMedia?.('(prefers-color-scheme: dark)');
function firstPaint() {
  let theme = null, language = 'en';
  try {
    theme = localStorage.getItem('prism.ui.theme');
    language = localStorage.getItem('prism.ui.lang') || language;
  } catch { /* storage can be disabled */ }
  return { theme, language };
}
let saved = firstPaint();
let pending = [];
function shownSettings() {
  const value = Object.assign({}, saved, ...pending.map((entry) => entry.patch));
  return { ...value, themePreference: value.theme, theme: value.theme ?? (systemTheme?.matches ? 'dark' : 'light') };
}
const prefs = store(shownSettings());
const showPrefs = () => prefs.set(shownSettings());
let accessRevision = 0, settingsRevision = 0, session = 0;
let retry, started = false;
let pathAtDisconnect;
let changingCredential = false;
let queue = Promise.resolve();

function applyAccess(value) {
  if (!value) return;
  accessRevision++;
  if (value.locked) {
    clearTimeout(retry);
    disconnectEvents();
    if (auth.getSnapshot().locked !== true) {
      advanceSession();
      session++;
      ++settingsRevision;
      pending = [];
      pathAtDisconnect = undefined;
      saved = firstPaint();
      showPrefs();
      invalidate('sessionEnd');
    }
    auth.set(value);
    return;
  }
  updateAuth({ ...value, startupError: null });
}

function applySettings(value) {
  ++settingsRevision;
  if (auth.getSnapshot().locked === true) return;
  if (!value) {
    void readInfo().catch(reportStartupError);
    return;
  }
  const missedSwitch = (pathAtDisconnect && pathAtDisconnect !== value.dbPath) ||
    (!events.connected() && saved.dbPath && saved.dbPath !== value.dbPath);
  pathAtDisconnect = undefined;
  saved = value;
  showPrefs();
  if (missedSwitch) invalidate('reset');
  if (auth.getSnapshot().unavailable) updateAuth({ unavailable: null });
}

let infoRead;
function readInfo() {
  const owner = session, revision = settingsRevision;
  if (infoRead?.owner === owner && infoRead.revision === revision) return infoRead.promise;
  const promise = request('/api/info').then(({ version, library }) => {
    if (session !== owner) return;
    const status = revision === settingsRevision ? { unavailable: library.available ? null : library } : {};
    updateAuth({ version, ...status });
  }).finally(() => { if (infoRead?.promise === promise) infoRead = null; });
  infoRead = { owner, revision, promise };
  return promise;
}

async function refreshAccess() {
  const rev = accessRevision;
  const value = await request('/api/access');
  if (rev === accessRevision) applyAccess(value);
}
async function refreshSettings() {
  const rev = settingsRevision;
  const value = await request('/api/settings');
  if (rev === settingsRevision) applySettings(value);
}
function reportStartupError(err) {
  if (err.name === 'AbortError') return;
  if (err.code === 'unauthorized' || err.code === 'libraryUnavailable' || auth.getSnapshot().locked) return;
  if (!saved.dbPath) updateAuth({ startupError: err.message });
}

async function bootstrap() {
  await refreshAccess();
  if (auth.getSnapshot().locked !== false) return;
  connectEvents();
  await Promise.all([refreshSettings(), readInfo()]);
}

function handleDisconnect() {
  pathAtDisconnect ??= saved.dbPath;
  // Browsers do not expose the HTTP status of an SSE connection failure.
  // Probe the public access endpoint for a revoked session, including on reconnect.
  clearTimeout(retry);
  retry = setTimeout(async () => {
    if (auth.getSnapshot().locked) return;
    try {
      await refreshAccess();
      if (!auth.getSnapshot().locked) connectEvents();
    } catch { handleDisconnect(); }
  }, 1200);
}

// Retire data left by the browser-only gallery, including its tab login.
function clearLegacyStorage() {
  for (const name of ['localStorage', 'sessionStorage']) {
    try {
      const storage = globalThis[name];
      if (!storage) continue;
      // Storage may reorder its remaining keys after a removal.
      const legacyKeys = [];
      for (let i = 0; i < storage.length; i++) {
        const key = storage.key(i);
        if (key?.startsWith('prism.mock.')) legacyKeys.push(key);
      }
      for (const key of legacyKeys) storage.removeItem(key);
    } catch { /* Browser storage may be disabled. */ }
  }
}

export function startAccess() {
  if (!started) {
    started = true;
    clearLegacyStorage();
    systemTheme?.addEventListener('change', showPrefs);
    onApiError((err) => {
      if (err.code === 'unauthorized' && !changingCredential) applyAccess({ locked: true });
      else if (err.code === 'libraryUnavailable') void readInfo().catch(reportStartupError);
    });
    events.subscribe((topic, value) => {
      if (topic === 'access') {
        if (value) applyAccess(value);
        else void refreshAccess().catch(reportStartupError);
      } else if (topic === 'settings') applySettings(value);
      else if (topic === 'disconnected') handleDisconnect();
      else if (topic === 'reset' || topic === 'reconnect') {
        void bootstrap().catch(reportStartupError);
      }
    });
  }
  updateAuth({ startupError: null });
  return bootstrap().catch(reportStartupError);
}

function failed(err) {
  return { ok: false, error: err.code, message: err.message, retryIn: err.retryIn };
}
async function changeAccess(path, method, body, rotatesCookie = false) {
  // An open stream carries the cookie it was opened with. Stop it before this
  // client changes credentials so it cannot deliver its own obsolete lock event.
  if (rotatesCookie) {
    changingCredential = true;
    clearTimeout(retry);
    disconnectEvents(auth.getSnapshot().locked === false);
  }
  try {
    await request(path, { method, body });
  } catch (err) {
    if (rotatesCookie) {
      changingCredential = false;
      if (err.code === 'unauthorized') applyAccess({ locked: true });
      else if (auth.getSnapshot().locked === false) connectEvents();
    }
    return failed(err);
  }
  if (rotatesCookie) { advanceSession(); changingCredential = false; }
  if (path === '/api/session' && method === 'DELETE') applyAccess({ locked: true });
  try {
    if (rotatesCookie) await bootstrap();
    else await refreshAccess();
  } catch (err) {
    // A successful write has already committed; re-read it instead of sending
    // the operation again when its follow-up read loses the connection.
    if (err.code !== 'unauthorized' && path === '/api/session' && method === 'POST' && auth.getSnapshot().locked) {
      updateAuth({ locked: null });
    }
    reportStartupError(err);
  }
  return { ok: true };
}

export const access = {
  subscribe: auth.subscribe,
  getSnapshot: auth.getSnapshot,
  login: (password) => changeAccess('/api/session', 'POST', { password }, true),
  lock: () => changeAccess('/api/session', 'DELETE', undefined, true),
  setPassword: (body) => changeAccess('/api/access/password', 'PUT', body, true),
  disablePassword: (current) => changeAccess('/api/access/password', 'DELETE', { current }, true),
  setServer: (enabled) => changeAccess('/api/access/server', 'PUT', { enabled }),
  setMcp: (enabled) => changeAccess('/api/access/mcp', 'PUT', { enabled }),
  completeSetup: ({ password, server, mcp }) => changeAccess('/api/setup', 'POST', { server, mcp, ...(password && { password }) }, true),
};

export const settings = {
  subscribe: prefs.subscribe,
  getSnapshot: prefs.getSnapshot,
  update(patch) {
    const owner = session, path = saved.dbPath;
    const entry = { patch: 'dbPath' in patch ? {} : patch };
    pending.push(entry);
    showPrefs();
    // Preserve click order and keep later optimistic edits on top of each
    // push. A queued edit belongs to the gallery that received the click.
    const write = async () => {
      try {
        if (owner !== session || path !== saved.dbPath) return { ok: false, error: 'switching' };
        const rev = settingsRevision;
        const result = await request('/api/settings', { method: 'PATCH', body: patch });
        if (rev === settingsRevision && owner === session) applySettings(result);
        return { ok: true };
      } catch (err) { return failed(err); }
      finally { pending = pending.filter((item) => item !== entry); showPrefs(); }
    };
    queue = queue.then(write);
    return queue;
  },
};

export const folders = {
  async roots() {
    const { roots, common } = await request('/api/fs/roots');
    return { drives: roots, places: common.map(({ name, path }) => ({ id: name.toLowerCase(), path })) };
  },
  async list(path, { accept = [] } = {}) {
    const query = new URLSearchParams({ path });
    for (const extension of accept) query.append('accept', extension);
    try {
      const { folders, ...dir } = await request('/api/fs/list?' + query);
      return { ok: true, ...dir, entries: folders.map(({ hasDatabase, ...entry }) => ({ ...entry, library: hasDatabase })) };
    } catch (err) { return failed(err); }
  },
  async create(parent, name) {
    try { return { ok: true, ...await request('/api/fs/folders', { method: 'POST', body: { parent, name } }) }; }
    catch (err) { return failed(err); }
  },
};

const keysPath = '/api/mcp/keys';
async function keyChange(path, method, body) {
  try {
    const result = await request(path, { method, body });
    if (!events.connected()) invalidate('mcp');
    return method === 'PATCH' ? { ok: true, key: result } : { ok: true, ...result };
  } catch (err) { return failed(err); }
}
export const mcpRemote = {
  PERMISSIONS: {
    group: ['query', 'edit', 'delete'],
    colorGroup: ['query', 'create', 'edit', 'delete'],
    file: ['query', 'create', 'edit', 'delete'],
  },
  keys: () => request(keysPath),
  create: (body) => keyChange(keysPath, 'POST', body),
  update: (id, body) => keyChange(keysPath + '/' + encodeURIComponent(id), 'PATCH', body),
  remove: (id) => keyChange(keysPath + '/' + encodeURIComponent(id), 'DELETE'),
  regenerate: (id) => keyChange(keysPath + '/' + encodeURIComponent(id) + '/regenerate', 'POST'),
  clientConfig: (url, secret) => JSON.stringify({ mcpServers: { prism: { type: 'http', url, headers: { Authorization: 'Bearer ' + secret } } } }, null, 2),
};
