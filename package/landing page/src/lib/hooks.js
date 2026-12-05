// Small hooks shared by the sections.
import { useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';

/** Is the element on (or near) the screen? `once`: stays true after the first time. */
export function useInView(ref, { rootMargin = '0px', threshold = 0, once = false } = {}) {
  const [seen, setSeen] = useState(false);
  useEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    const io = new IntersectionObserver(([e]) => {
      if (e.isIntersecting) { setSeen(true); if (once) io.disconnect(); } else if (!once) setSeen(false);
    }, { rootMargin, threshold });
    io.observe(el);
    return () => io.disconnect();
  }, [ref, rootMargin, threshold, once]);
  return seen;
}

/** A media query, live. */
export function useMedia(query) {
  return useSyncExternalStore(
    (cb) => { const m = matchMedia(query); m.addEventListener('change', cb); return () => m.removeEventListener('change', cb); },
    () => matchMedia(query).matches,
    () => false,
  );
}

export const useReducedMotion = () => useMedia('(prefers-reduced-motion: reduce)');

/**
 * Scroll-driven scenes without re-rendering: `onFrame(p, el)` runs once per animation frame while the element is
 * near the screen, with p = how far its scroll track has been travelled (0 when its top meets the viewport's top,
 * 1 when its bottom meets the viewport's bottom). Writes go straight to styles.
 */
export function useScrollScene(ref, onFrame) {
  const cb = useRef(onFrame);
  cb.current = onFrame;
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return undefined;
    let raf = 0, near = false;
    const run = () => {
      raf = 0;
      const r = el.getBoundingClientRect();
      const track = Math.max(1, r.height - innerHeight);
      cb.current(Math.min(1, Math.max(0, -r.top / track)), el, r);
    };
    const kick = () => { if (near && !raf) raf = requestAnimationFrame(run); };
    const io = new IntersectionObserver(([e]) => { near = e.isIntersecting; kick(); }, { rootMargin: '50% 0px' });
    io.observe(el);
    addEventListener('scroll', kick, { passive: true });
    addEventListener('resize', kick);
    run();
    return () => { io.disconnect(); removeEventListener('scroll', kick); removeEventListener('resize', kick); cancelAnimationFrame(raf); };
  }, [ref]);
}

/** A value that follows the clock: re-renders every `ms` while `on`. */
export function useTicker(on, ms) {
  const [n, setN] = useState(0);
  useEffect(() => {
    if (!on) return undefined;
    const id = setInterval(() => setN((x) => x + 1), ms);
    return () => clearInterval(id);
  }, [on, ms]);
  return n;
}

export const clamp = (x, a, b) => Math.max(a, Math.min(b, x));
export const lerp = (a, b, t) => a + (b - a) * t;
/** Progress of p through [a, b], clamped to 0…1. */
export const span = (p, a, b) => clamp((p - a) / (b - a), 0, 1);
export const easeOut = (t) => 1 - Math.pow(1 - t, 3);
export const easeInOut = (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
export const cx = (...a) => a.filter(Boolean).join(' ');
