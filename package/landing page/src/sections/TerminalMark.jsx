// The large Prism mark from the app's terminal (package/backend/internal/tui/mark.go), drawn cell for cell: the prism
// in half-cell blocks (two across and two down per terminal cell, so its sides step at the logo's 62°), the light in
// one-eighth lines (eight heights to a row, so a ray climbs smoothly), and a few faint stars. The light brightens in
// turn — the beam, then the rays — as it does in the terminal while there is work under way.
import s from './Inside.module.css';

const ROWS = [
  '', '',
  '.................................PF',
  '................................PPFF',
  '...............................PPPPFF',
  '..............................PPPPPFFF',
  '.............................PPPPPPFFFF',
  '............................PPPPPPPPFFFF',
  '...........................PPPPPPPPPFFFFF',
  '..........................PPPPPPPPPPPFFFFF',
  '.........................PPPPPPPPPPPPFFFFFF',
  '........................PPPPPPPPPPPPPFFFFFFF',
  '.......................PPPPPPPPPPPPPPPFFFFFFF',
  '......................PPPPPPPPPPPPPPPPFFFFFFFF',
  '.....................PPPPPPPPPPPPPPPPPPFFFFFFFF',
  '....................PPPPPPPPPPPPPPPPPPPFFFFFFFFF',
];
// from the centre of the first cell to the centre of the last, in cells and rows; strength and place on the path at each end
const LIGHT = [
  { key: 'y', x0: 1.5, y0: 7.55, x1: 11.5, y1: 5.3, f0: 0.08, f1: 1, a0: 0, a1: 0.4 },
  { key: 'g', x0: 20.5, y0: 3.27, x1: 41.5, y1: 0.15, f0: 1, f1: 0.14, a0: 0.45, a1: 1 },
  { key: 'r', x0: 21.5, y0: 4.27, x1: 41.5, y1: 3.92, f0: 1, f1: 0.14, a0: 0.47, a1: 1 },
  { key: 'b', x0: 22.5, y0: 5.27, x1: 41.5, y1: 7.8, f0: 1, f1: 0.14, a0: 0.49, a1: 1 },
];
const STARS = [[2, 1, 0.75], [8, 0, 0.5], [13, 2, 0.62], [5, 4, 0.42], [26, 1, 0.55], [39, 2, 0.48], [33, 5, 0.4]];
const COLOR = { y: '#e9c460', g: '#e3c066', r: '#dc8f84', b: '#86a5da' };
const CW = 10, CH = 20;          // a terminal cell

export function TerminalMark() {
  const half = [];
  ROWS.forEach((row, r) => [...row].forEach((ch, c) => {
    if (ch === '.') return;
    // lighter towards the tip, darker towards the base, as the terminal shades it
    const shade = 1 - (r - 2) / 14 * 0.22;
    half.push(<rect key={`${r}.${c}`} x={c * CW / 2} y={r * CH / 2} width={CW / 2 + 0.3} height={CH / 2 + 0.3}
      fill={ch === 'P' ? `rgb(${Math.round(240 * shade)},${Math.round(231 * shade)},${Math.round(210 * shade)})` : `rgb(${Math.round(176 * shade)},${Math.round(166 * shade)},${Math.round(146 * shade)})`} />);
  }));
  // each line of light is one group, so the pulse animates four things rather than a hundred cells
  const light = LIGHT.map((l) => {
    const cells = [];
    const c0 = Math.round(l.x0 - 0.5), c1 = Math.round(l.x1 - 0.5);
    for (let c = c0; c <= c1; c++) {
      const t = (c + 0.5 - l.x0) / (l.x1 - l.x0);
      const y = l.y0 + (l.y1 - l.y0) * t, row = Math.floor(y), eighth = Math.min(7, Math.floor((y - row) * 8));
      cells.push(<rect key={c} x={c * CW} y={row * CH + eighth * CH / 8} width={CW} height={CH / 8} opacity={l.f0 + (l.f1 - l.f0) * t} />);
    }
    return <g key={l.key} fill={COLOR[l.key]} className={s.lightCell} style={{ '--a': l.a0.toFixed(2) }}>{cells}</g>;
  });
  return (
    <svg viewBox={`0 0 ${42 * CW} ${8 * CH}`} className={s.mark} aria-hidden="true">
      {STARS.map(([x, y, b], i) => <circle key={i} cx={x * CW + CW / 2} cy={y * CH + CH / 2} r="1.6" fill="#e8e3d6" opacity={b} className={s.star} style={{ '--d': `${i * 0.7}s` }} />)}
      {light}
      {half}
    </svg>
  );
}
