import { request } from './http.js';

const listeners = new Set();
const topics = ['tasks', 'models', 'gpuInference', 'index', 'reminder', 'settings', 'access',
  'library', 'viewed', 'language', 'mcp', 'snapshots', 'snapshotLoading', 'exports', 'activity', 'reset'];
let stream;
let opened = false;
let generation = 0;
let connectionRevision = 0;

export const events = {
  subscribe(listener) {
    listeners.add(listener);
    return () => listeners.delete(listener);
  },
  generation: () => generation,
  connectionRevision: () => connectionRevision,
  connected: () => stream?.readyState === 1,
};

export function invalidate(topic, value) {
  if (topic === 'reset' || topic === 'sessionEnd') generation++;
  if (topic === 'reconnect') connectionRevision++;
  for (const listener of listeners) listener(topic, value);
}

export function connectEvents() {
  if (stream && stream.readyState !== EventSource.CLOSED) return;
  const source = new EventSource('/api/events');
  stream = source;
  source.onopen = () => {
    if (stream !== source) return;
    const reconnect = opened;
    opened = true;
    invalidate(reconnect ? 'reconnect' : 'connected');
  };
  source.onerror = () => { if (stream === source) invalidate('disconnected'); };
  for (const topic of topics) {
    source.addEventListener(topic, event => {
      if (stream === source) invalidate(topic, JSON.parse(event.data));
    });
  }
}

export function disconnectEvents(keepHistory = false) {
  stream?.close();
  stream = undefined;
  if (!keepHistory) opened = false;
}

// The server sends full live values on subscribe. A reset also needs fresh
// snapshots even when the connection itself stayed open.
export function liveStore(topic, path, initial, adapt = value => value) {
  let snapshot = initial;
  let revision = 0;
  const subscribers = new Set();
  const publish = value => {
    snapshot = value == null ? initial : adapt(value);
    for (const notify of subscribers) notify();
  };
  events.subscribe((name, value) => {
    if (name === topic || name === 'sessionEnd') {
      revision++;
      publish(name === topic ? value : null);
    } else if (name === 'reset' || name === 'reconnect') {
      const current = ++revision;
      if (name === 'reset') publish(null);
      request(path).then(fresh => { if (revision === current) publish(fresh); }).catch(() => {});
    }
  });
  return {
    getSnapshot: () => snapshot,
    subscribe(notify) {
      subscribers.add(notify);
      return () => subscribers.delete(notify);
    },
  };
}
