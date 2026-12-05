// Time spent in Prism, for the activity record: about once a minute the page tells the data layer how long it has been
// in use since the last time — while it is on screen and someone has touched it within the last few minutes (a
// slideshow left running in an empty room is not time spent). Hidden time is never counted.
import { useEffect } from 'react';
import { stats } from '../data/api/stats.js';

const BEAT_MS = 60_000;
const IDLE_MS = 5 * 60_000;
const INPUT = ['pointerdown', 'pointermove', 'keydown', 'wheel', 'touchstart'];

/** Start the clock (once, in the app shell). */
export function usePresenceClock() {
  useEffect(() => startPresenceClock(stats.present), []);
}

export function startPresenceClock(report) {
  let last = performance.now();
  let activeUntil = last + IDLE_MS;
  let visible = document.visibilityState === 'visible';
  let remainder = 0;

  const measure = (now) => {
    if (visible) remainder += Math.max(0, Math.min(now, activeUntil) - last);
    last = now;
  };
  const touched = () => {
    const now = performance.now();
    if (now >= activeUntil) measure(now);
    activeUntil = now + IDLE_MS;
  };
  const beat = () => {
    measure(performance.now());
    const seconds = Math.floor(remainder / 1000);
    if (seconds > 0) report(seconds);
    remainder %= 1000;
  };
  const onVisibility = () => {
    // Charge the interval to the previous visibility state.
    beat();
    visible = document.visibilityState === 'visible';
  };
  for (const e of INPUT) window.addEventListener(e, touched, { passive: true, capture: true });
  document.addEventListener('visibilitychange', onVisibility);
  const id = setInterval(beat, BEAT_MS);
  return () => {
    clearInterval(id);
    for (const e of INPUT) window.removeEventListener(e, touched, { capture: true });
    document.removeEventListener('visibilitychange', onVisibility);
  };
}
