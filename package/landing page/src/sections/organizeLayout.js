// Where every tile and every colour group sits on the group page, for one state of its controls — the same three
// layouts as the app (src/ui/pages/group/layout.js there): one colour group per row, two per row (each into the
// shorter column), or flowing on from one to the next. Pure: the page moves each tile from its old place to its new.
import { justify } from '../lib/justify.js';

const GAP = 8;          // between tiles
const PAD = 12;         // inside a colour group
const HEAD = 44;        // a colour group's title row (one / two per row)
const LABEL = 28;       // a run's small title (flowing)
const BETWEEN = 16;     // between colour groups

/**
 * @param o.width   the page's width
 * @param o.files   [{ id, ratio }] in browsing order
 * @param o.sections [{ id, color, files: [id] }] colour groups in order (the files outside any come last, color null)
 * @param o.layout  'single' | 'double' | 'mixed'
 * @param o.perRow  how many tiles side by side across the whole width
 * @param o.square  square tiles instead of the pictures' own proportions
 * @param o.limit   tiles shown per colour group (0: all); o.open: colour groups shown in full anyway
 * @param o.folded  colour groups folded away
 * @returns {{ height, tiles: { [id]: { x, y, w, h, hidden } }, regions: [{ key, section, x, y, w, h, kind, more, cont, open, last }] }}
 */
export function layoutGroupPage(o) {
  const { width, files, sections, layout, perRow, square, limit, open, folded } = o;
  const ratio = Object.fromEntries(files.map((f) => [f.id, square ? 1 : f.ratio]));
  const avg = square ? 1 : files.reduce((a, f) => a + Math.min(2.4, Math.max(0.5, f.ratio)), 0) / Math.max(1, files.length);
  const unit = (width - (perRow - 1) * GAP) / perRow;
  const target = unit / avg;                       // a row this tall holds perRow tiles on average
  const tiles = {}, regions = [];

  const shown = (sec) => {
    if (layout !== 'mixed' && folded.has(sec.id)) return [];
    return limit && !open.has(sec.id) ? sec.files.slice(0, limit) : sec.files;
  };
  /** Rows of tiles inside a width, placed from (x0, y0); returns the height used. */
  const place = (ids, x0, y0, w) => {
    if (!ids.length) return 0;
    let y = y0;
    if (square) {
      const n = Math.max(1, Math.round((w + GAP) / (unit + GAP)));
      const size = (w - (n - 1) * GAP) / n;
      ids.forEach((id, i) => { tiles[id] = { x: x0 + (i % n) * (size + GAP), y: y0 + Math.floor(i / n) * (size + GAP), w: size, h: size }; });
      return Math.ceil(ids.length / n) * (size + GAP) - GAP;
    }
    for (const row of justify(ids.map((id) => ({ id, ratio: ratio[id] })), { width: w, target, gap: GAP })) {
      let x = x0;
      for (const it of row.items) { tiles[it.id] = { x, y, w: it.width, h: row.height }; x += it.width + GAP; }
      y += row.height + GAP;
    }
    return y - y0 - GAP;
  };
  /** Tiles not on show gather, unseen, at a point (the colour group's title, or its last tile). */
  const hide = (sec, ids, at) => {
    for (const id of sec.files) if (!ids.includes(id)) tiles[id] = { ...at, w: Math.min(at.w, 48), h: Math.min(at.h, 48), hidden: true };
  };

  if (layout === 'mixed') {
    // one flow: a sliver of room between colour groups, then every run gets its own band and title
    const items = [];
    sections.forEach((sec, k) => {
      const ids = shown(sec);
      if (!ids.length) return;
      if (items.length) items.push({ id: `gap:${k}`, ratio: 0.08 });
      for (const id of ids) items.push({ id, ratio: ratio[id] });
    });
    const owner = {};
    sections.forEach((sec) => shown(sec).forEach((id) => { owner[id] = sec; }));
    let y = 0;
    const seen = new Set();
    const rows = square
      ? justify(items, { width, target: unit, gap: GAP, minRatio: 0.05 })
      : justify(items, { width, target, gap: GAP, minRatio: 0.05 });
    const isGap = (it) => it.id.startsWith('gap:');
    for (const row of rows) {
      // the room between colour groups only counts between two of them: at a row's ends it goes, and a full row
      // is stretched back to the edge
      let list = row.items;
      const full = list.reduce((a, it) => a + it.width, 0) + GAP * (list.length - 1) >= width - 2;
      while (list.length && isGap(list[0])) list = list.slice(1);
      while (list.length && isGap(list[list.length - 1])) list = list.slice(0, -1);
      if (full && list.length < row.items.length) {
        const k = (width - GAP * (list.length - 1)) / list.reduce((a, it) => a + it.width, 0);
        list = list.map((it) => ({ ...it, width: it.width * k }));
      }
      let x = 0, run = null;
      const runs = [];
      for (const it of list) {
        const sec = owner[it.id];
        if (sec) {
          tiles[it.id] = { x, y: y + LABEL, w: it.width, h: row.height };
          if (!run || run.sec !== sec) { run = { sec, x0: x, x1: x + it.width }; runs.push(run); } else run.x1 = x + it.width;
        } else run = null;
        x += it.width + GAP;
      }
      for (const r of runs) {
        const n = regions.filter((g) => g.section === r.sec.id).length;
        regions.push({
          key: `${r.sec.id}:${n}`, section: r.sec.id, kind: 'run', x: r.x0 - 6, y, w: r.x1 - r.x0 + 12, h: LABEL + row.height + 8,
          cont: seen.has(r.sec.id),
        });
        seen.add(r.sec.id);
      }
      y += LABEL + row.height + 8 + 10;
    }
    // a run that carries on in the next row opens at its end; the run that carries it on opens at its start
    for (const sec of sections) {
      const own = regions.filter((g) => g.section === sec.id);
      own.forEach((g, i) => { g.open = i < own.length - 1; g.last = i === own.length - 1; });
      const ids = shown(sec);
      if (ids.length < sec.files.length && ids.length) hide(sec, ids, tiles[ids[ids.length - 1]]);
      if (own.length) own[0].more = sec.files.length - ids.length;
    }
    return { height: Math.max(0, y - 10), tiles, regions };
  }

  const colW = layout === 'double' ? (width - BETWEEN) / 2 : width;
  const colY = layout === 'double' ? [0, 0] : [0];
  for (const sec of sections) {
    const c = colY.length > 1 && colY[1] < colY[0] - 1 ? 1 : 0;
    const x = c * (colW + BETWEEN), y = colY[c];
    const ids = shown(sec);
    const inner = place(ids, x + PAD, y + HEAD, colW - 2 * PAD);
    const h = HEAD + (inner ? inner + PAD : 0);
    regions.push({ key: `${sec.id}:0`, section: sec.id, kind: 'block', x, y, w: colW, h, more: sec.files.length - ids.length, folded: folded.has(sec.id) });
    if (ids.length < sec.files.length) hide(sec, ids, ids.length ? tiles[ids[ids.length - 1]] : { x: x + 18, y: y + 10, w: 24, h: 24 });
    colY[c] = y + h + BETWEEN;
  }
  return { height: Math.max(...colY) - BETWEEN, tiles, regions };
}
