// The sky behind the night chapters: two layers of stars that drift at different speeds as the page scrolls (so the
// night has depth), a few brighter stars that twinkle, three slow glows in the colours of the mark's rays, and the
// app's grain. Fixed behind everything; the night chapters are transparent and the paper chapters cover it.
// Only transforms move, so scrolling never repaints it.
import { useEffect, useMemo, useRef } from 'react';
import { seeded } from '../gallery/random.js';
import { useReducedMotion } from '../lib/hooks.js';
import s from './NightSky.module.css';

const TILE = 560;

/** A tile of stars, drawn once: `n` of them, `big` the largest radius. */
function starTile(seed, n, big) {
  const r = seeded(seed);
  const k = Math.min(2, window.devicePixelRatio || 1);
  const c = document.createElement('canvas');
  c.width = c.height = TILE * k;
  const g = c.getContext('2d');
  g.scale(k, k);
  const tints = ['246,240,222', '246,240,222', '246,240,222', '233,196,96', '148,172,222', '220,143,132'];
  for (let i = 0; i < n; i++) {
    const x = r.range(0, TILE), y = r.range(0, TILE), rad = r.range(0.3, big) * (r.chance(0.08) ? 1.6 : 1);
    const a = r.range(0.14, 0.62);
    const tint = r.pick(tints);
    // a star near a tile edge is drawn on the far side too, so the tiles meet without a seam
    for (const dx of [0, -TILE, TILE]) for (const dy of [0, -TILE, TILE]) {
      if ((dx && Math.abs(x + dx - TILE / 2) > TILE / 2 + 6) || (dy && Math.abs(y + dy - TILE / 2) > TILE / 2 + 6)) continue;
      const grad = g.createRadialGradient(x + dx, y + dy, 0, x + dx, y + dy, rad * 2.4);
      grad.addColorStop(0, `rgba(${tint},${a})`);
      grad.addColorStop(0.35, `rgba(${tint},${a * 0.55})`);
      grad.addColorStop(1, `rgba(${tint},0)`);
      g.fillStyle = grad;
      g.fillRect(x + dx - rad * 2.4, y + dy - rad * 2.4, rad * 4.8, rad * 4.8);
    }
  }
  return c.toDataURL('image/png');
}

const SPEEDS = [0.05, 0.13];

export function NightSky() {
  const far = useRef(null), near = useRef(null);
  const reduce = useReducedMotion();
  const tiles = useMemo(() => [starTile('sky|far', 130, 0.85), starTile('sky|near', 46, 1.5)], []);
  const twinkles = useMemo(() => {
    const r = seeded('sky|twinkle');
    return Array.from({ length: 22 }, () => ({ x: r.range(2, 98), y: r.range(2, 98), s: r.range(1.6, 3.2), d: r.range(0, 7), t: r.range(3.5, 7.5), gold: r.chance(0.4) }));
  }, []);

  useEffect(() => {
    if (reduce) return undefined;
    let raf = 0;
    const move = () => {
      raf = 0;
      const y = scrollY;
      [far.current, near.current].forEach((el, i) => {
        if (el) el.style.transform = `translate3d(0, ${-((y * SPEEDS[i]) % TILE)}px, 0)`;
      });
    };
    const on = () => { if (!raf) raf = requestAnimationFrame(move); };
    move();
    addEventListener('scroll', on, { passive: true });
    return () => { removeEventListener('scroll', on); cancelAnimationFrame(raf); };
  }, [reduce]);

  return (
    <div className={s.sky} aria-hidden="true">
      <div className={`${s.glow} ${s.gold}`} />
      <div className={`${s.glow} ${s.rose}`} />
      <div className={`${s.glow} ${s.cobalt}`} />
      <div ref={far} className={s.stars} style={{ backgroundImage: `url(${tiles[0]})` }} />
      <div ref={near} className={s.stars} style={{ backgroundImage: `url(${tiles[1]})` }} />
      <div className={s.twinkles}>
        {twinkles.map((p, i) => (
          <i key={i} data-gold={p.gold || undefined} style={{ left: `${p.x}%`, top: `${p.y}%`, width: p.s, height: p.s, animationDelay: `${-p.d}s`, animationDuration: `${p.t}s` }} />
        ))}
      </div>
      <div className={s.grain} />
    </div>
  );
}
