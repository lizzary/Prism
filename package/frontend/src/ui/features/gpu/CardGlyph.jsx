// A graphics card in Prism's line work, a size up from the `gpu` icon: the bracket, the board, a fan with its
// blades, the heatsink's fins, the gold contacts. It acts out where the card stands — dashed while nothing is set up,
// a light sweeping across it while the cards are checked, its fan spinning while Prism runs the test on it, lit (and
// spinning up once) when GPU acceleration turns on, faded when it can't be used.
import { useEffect, useId, useRef, useState } from 'react';
import s from './CardGlyph.module.css';

const CX = 20, CY = 15.5;
const f = (n) => n.toFixed(2);
const at = (deg, r) => [CX + r * Math.cos((deg * Math.PI) / 180), CY + r * Math.sin((deg * Math.PI) / 180)];
/** Five swept blades, each from the hub to the shroud. */
const BLADES = Array.from({ length: 5 }, (_, k) => {
  const a = k * 72 - 90;
  const [x0, y0] = at(a, 1.9), [cx, cy] = at(a + 10, 4.6), [x1, y1] = at(a + 54, 5.1);
  return `M${f(x0)} ${f(y0)}Q${f(cx)} ${f(cy)} ${f(x1)} ${f(y1)}`;
}).join('');

/**
 * state: 'idle' (nothing set up) · 'scan' (being checked) · 'ready' · 'test' (the runtime's test run) · 'off' (can't
 * be used). lit: GPU acceleration is on with this card.
 */
export function CardGlyph({ state = 'ready', lit = false, size = 48, className }) {
  const light = 'gpu-scan-' + useId().replace(/[^\w-]/g, '');
  // spin the fan up when the card is switched on — not when it is first shown already on
  const was = useRef(lit);
  const [spin, setSpin] = useState(0);
  useEffect(() => {
    if (lit && !was.current) setSpin((n) => n + 1);
    was.current = lit;
  }, [lit]);
  return (
    <span className={`${s.wrap} ${className ?? ''}`} data-state={state} data-lit={lit || undefined} style={{ width: size, height: (size * 32) / 48 }} aria-hidden="true">
      <svg viewBox="0 0 48 32" className={s.svg}>
        <path className={s.bracket} d="M5 4.5v23M5 4.5h2.4M5 27.5h2" />
        <rect className={s.board} x="7.5" y="7" width="36" height="17" rx="2.6" />
        <circle className={s.halo} cx={CX} cy={CY} r="6.4" />
        <circle className={s.shroud} cx={CX} cy={CY} r="6.4" />
        <g className={s.rotor} key={spin} data-spin={spin > 0 || undefined}>
          <path className={s.blades} d={BLADES} />
          <circle className={s.hub} cx={CX} cy={CY} r="1.5" />
        </g>
        <path className={s.fins} d="M31 10.6v9.8M34.2 10.6v9.8M37.4 10.6v9.8M40.6 10.6v9.8" />
        <path className={s.pins} d="M12 26.7h21.5" />
        {state === 'scan' && (
          // being checked: a band of starlight runs along the card's own lines
          <g className={s.scan} stroke={`url(#${light})`}>
            <defs>
              <linearGradient id={light} gradientUnits="userSpaceOnUse" x1="-14" y1="0" x2="0" y2="0">
                <stop offset="0" style={{ stopColor: 'var(--star)', stopOpacity: 0 }} />
                <stop offset="0.5" style={{ stopColor: 'var(--star)' }} />
                <stop offset="1" style={{ stopColor: 'var(--star)', stopOpacity: 0 }} />
                <animateTransform attributeName="gradientTransform" type="translate" from="-4 0" to="66 0" dur="1.9s" repeatCount="indefinite"
                  calcMode="spline" keyTimes="0;1" keySplines="0.65 0 0.35 1" />
              </linearGradient>
            </defs>
            <path d="M5 4.5v23" />
            <rect x="7.5" y="7" width="36" height="17" rx="2.6" />
            <circle cx={CX} cy={CY} r="6.4" />
            <path d={BLADES} />
            <path d="M31 10.6v9.8M34.2 10.6v9.8M37.4 10.6v9.8M40.6 10.6v9.8" />
          </g>
        )}
      </svg>
    </span>
  );
}
