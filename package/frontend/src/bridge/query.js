// A small stale-while-revalidate cache between the UI and the data layer.
// Each query names the change topics it depends on; when the data layer announces a topic, live queries refetch.
import { use, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import { events } from '../data/api/index.js';

const cache = new Map();        // key → last data
const active = new Map();       // key → Set(refetch)
const pending = new Map();
const isBoundary = topic => topic === 'sessionEnd' || topic === 'reset';
const invalidates = (topic, key) => isBoundary(topic) || topic === 'reconnect' || topic === 'connected' ||
  topic === 'language' || key.split('|', 1)[0].split(',').includes(topic);

events.subscribe((topic) => {
  for (const key of cache.keys()) if (invalidates(topic, key)) cache.delete(key);
  for (const key of pending.keys()) if (invalidates(topic, key)) pending.delete(key);
  // The session gate remounts the gallery at a boundary, including its active queries.
  if (isBoundary(topic)) return;
  for (const [key, set] of active) {
    if (invalidates(topic, key)) for (const fn of set) fn();
  }
});

// A prefetch, a newly opened panel and its child queries may all ask for the
// same data. Share the request until it settles or its topics change.
function fetchOnce(key, fetcher) {
  const existing = pending.get(key);
  if (existing) return existing;
  const work = fetcher();
  pending.set(key, work);
  work.then(data => {
    if (pending.get(key) === work) {
      cache.set(key, data);
      pending.delete(key);
    }
  }, () => { if (pending.get(key) === work) pending.delete(key); });
  return work;
}

/**
 * useQuery(key, fetcher, topics) → { data, loading, error, refetch }
 * The previous data stays visible while a new key loads (no flashes between pages).
 * Pass key = null to skip.
 */
export function useQuery(key, fetcher, topics = []) {
  const full = key == null ? null : `${topics.join(',')}|${key}`;
  const [state, setState] = useState(() => ({ data: full ? cache.get(full) : undefined, loading: full != null, error: null }));
  const fetchRef = useRef(fetcher);
  fetchRef.current = fetcher;

  useEffect(() => {
    if (full == null) { setState({ data: undefined, loading: false, error: null }); return undefined; }
    let alive = true, seq = 0;
    const run = () => {
      const mine = ++seq;
      const generation = events.generation();
      setState((s) => ({ data: cache.has(full) ? cache.get(full) : s.data, loading: true, error: null }));
      fetchOnce(full, fetchRef.current).then(
        (data) => { if (!alive || mine !== seq || generation !== events.generation()) return; setState({ data, loading: false, error: null }); },
        (error) => { if (!alive || mine !== seq || generation !== events.generation()) return; setState((s) => ({ ...s, loading: false, error })); },
      );
    };
    run();
    if (!active.has(full)) active.set(full, new Set());
    active.get(full).add(run);
    return () => { alive = false; active.get(full)?.delete(run); if (!active.get(full)?.size) active.delete(full); };
  }, [full]);

  return { ...state, refetch: () => { pending.delete(full); for (const fn of active.get(full) ?? []) fn(); } };
}

/** Load a query into the cache ahead of time, so the view that asks for it first renders with it at once. */
export function prefetch(key, fetcher, topics = []) {
  const full = `${topics.join(',')}|${key}`;
  if (!cache.has(full) && !active.has(full)) fetchOnce(full, fetcher);
}

// ------------------------------------------------------------------ suspense queries (page data)
// Pages read their data through Suspense, so a navigation inside startTransition keeps the current page on screen
// until the next one is ready — and the view transition can morph between two complete pages.
const suspended = new Map();      // key → { status, data, error, promise, fetcher, listeners }

events.subscribe((topic) => {
  for (const [key, e] of suspended) {
    if (!invalidates(topic, key)) continue;
    if (isBoundary(topic) || !e.listeners.size) { suspended.delete(key); continue; }
    const seq = ++e.sequence;
    e.fetcher().then(data => {
      if (e.sequence !== seq || suspended.get(key) !== e) return;
      e.data = data;
      for (const fn of e.listeners) fn();
    }, () => {});
  }
});

function suspenseEntry(full, fetcher) {
  let e = suspended.get(full);
  if (!e) {
    e = { sequence: 0, listeners: new Set(), fetcher };
    e.subscribe = fn => { e.listeners.add(fn); return () => e.listeners.delete(fn); };
    e.snapshot = () => e.data;
    const p = fetcher();
    // React reads status/value on the thenable, so a settled promise never suspends again
    p.then((d) => { p.status = 'fulfilled'; p.value = d; e.data = d; },
      (err) => { p.status = 'rejected'; p.reason = err; });
    e.promise = p;
    suspended.set(full, e);
  }
  e.fetcher = fetcher;
  return e;
}

/** Start loading a page's data before the page is shown (after signing in), so it opens without a placeholder. */
export function preloadSuspense(key, fetcher, topics = []) {
  return suspenseEntry(`${topics.join(',')}|${key}`, fetcher).promise.then(() => undefined, () => undefined);
}

/** useSuspenseQuery(key, fetcher, topics) → data. Suspends until the first load; later refreshes are silent. */
export function useSuspenseQuery(key, fetcher, topics = []) {
  const full = `${topics.join(',')}|${key}`;
  const e = suspenseEntry(full, fetcher);
  use(e.promise);
  return useSyncExternalStore(e.subscribe, e.snapshot);
}

/** Debounce a changing value (for search-as-you-type and live previews). */
export function useDebounced(value, ms) {
  const [v, setV] = useState(value);
  useEffect(() => { const t = setTimeout(() => setV(value), ms); return () => clearTimeout(t); }, [value, ms]);
  return v;
}
