// The whiteboard: every colour group a region, every file a card, on a table that goes on in every direction.
// Drag the table to move around, Ctrl + scroll (or the buttons) to zoom; pick up a card — or a few, with Ctrl or
// Shift — and drop them into another colour group: the regions make room, and the move can be undone. The minimap
// goes anywhere at a press; find lights up the cards it matches and flies to the first.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Icon } from '../icons/Icon.jsx';
import { CONFIGS, filesOf, srcOf } from '../gallery/library.js';
import { cx, clamp, useInView } from '../lib/hooks.js';
import s from './Board.module.css';

const CARD = 68, GAP = 8, PAD = 14, HEAD = 40, BETWEEN = 44, COLGAP = 56;
const COLUMNS = [['cold'], ['warm', 'violet'], ['ink', '_none']];
const PER = [5, 4, 4];
const TILT = (id) => ((id.split('-')[1] * 37) % 7) - 3;     // each card's own small angle when picked up

function layoutBoard(files, assign) {
  const regions = [], cards = {};
  let x = 0, bottom = 0;
  COLUMNS.forEach((ids, c) => {
    const n = PER[c], w = PAD * 2 + n * CARD + (n - 1) * GAP;
    let y = 0;
    for (const id of ids) {
      const members = files.filter((f) => assign[f.id] === id);
      const rows = Math.max(1, Math.ceil(members.length / n));
      const h = HEAD + rows * CARD + (rows - 1) * GAP + PAD;
      regions.push({ id, x, y, w, h, count: members.length });
      members.forEach((f, i) => { cards[f.id] = { x: x + PAD + (i % n) * (CARD + GAP), y: y + HEAD + Math.floor(i / n) * (CARD + GAP) }; });
      y += h + BETWEEN;
    }
    bottom = Math.max(bottom, y - BETWEEN);
    x += w + COLGAP;
  });
  return { regions, cards, w: x - COLGAP, h: bottom };
}

export function Board() {
  const { t } = useT();
  const files = useMemo(() => filesOf('starry'), []);
  const [assign, setAssign] = useState(() => Object.fromEntries(files.map((f) => [f.id, CONFIGS.tone.of(f) ?? '_none'])));
  const L = useMemo(() => layoutBoard(files, assign), [files, assign]);
  const color = Object.fromEntries(CONFIGS.tone.groups.map((g) => [g.id, g.color]));
  const nameOf = (id) => (id === '_none' ? t('board.noColor') : t(`data.tone.${id}`));

  const stage = useRef(null);
  const [size, setSize] = useState({ w: 1200, h: 640 });
  const [cam, setCam] = useState(null);                 // { x, y, z }: screen = board * z + (x, y)
  const [glide, setGlide] = useState(false);
  const [sel, setSel] = useState(() => new Set());
  const [drag, setDrag] = useState(null);               // { ids, from: board point, at: board point, over: region id }
  const [hover, setHover] = useState(null);
  const [toast, setToast] = useState(null);
  const [query, setQuery] = useState('');
  const [hinted, setHinted] = useState(false);
  const press = useRef(null);
  const near = useInView(stage, { rootMargin: '600px 0px', once: true });

  /** Everything in view, clear of the panels: the bar above, the minimap on the right. */
  const fit = (w = size.w, h = size.h) => {
    // a phone: start on the first colour group at a size the cards can be seen at; the rest is a drag away
    if (w < 640) {
      const first = L.regions[0], z = clamp((w - 32) / first.w, 0.5, 1);
      return { x: 16 - first.x * z, y: 126 - first.y * z, z };
    }
    const right = w > 760 ? 236 : 24, top = 78, bottom = 40;
    const z = clamp(Math.min((w - 48 - right) / L.w, (h - top - bottom) / L.h), 0.4, 1.35);
    return { x: 48 + (w - 48 - right - L.w * z) / 2, y: top + (h - top - bottom - L.h * z) / 2, z };
  };
  useLayoutEffect(() => {
    const ro = new ResizeObserver(([e]) => {
      const w = Math.round(e.contentRect.width), h = Math.round(e.contentRect.height);
      if (w > 0) { setSize({ w, h }); setCam((c) => c ?? fit(w, h)); }
    });
    ro.observe(stage.current);
    return () => ro.disconnect();
  }, []);   // eslint-disable-line react-hooks/exhaustive-deps

  const toBoard = (e) => {
    const r = stage.current.getBoundingClientRect();
    return { x: (e.clientX - r.left - cam.x) / cam.z, y: (e.clientY - r.top - cam.y) / cam.z };
  };
  const regionAt = (p) => L.regions.find((g) => p.x >= g.x && p.x <= g.x + g.w && p.y >= g.y && p.y <= g.y + g.h)?.id ?? null;
  const flyTo = (next) => { setGlide(true); setCam(next); clearTimeout(flyTo.t); flyTo.t = setTimeout(() => setGlide(false), 700); };

  // ------------------------------------------------------------------ pointer: pan the table, or pick up cards
  const onDown = (e) => {
    if (e.button > 0 || !cam || e.target.closest('[data-chrome]')) return;
    setHinted(true);
    const id = e.target.closest('[data-card]')?.dataset.card;
    stage.current.setPointerCapture(e.pointerId);
    if (id) {
      const add = e.ctrlKey || e.metaKey || e.shiftKey;
      let next = sel;
      if (add) { next = new Set(sel); if (next.has(id)) next.delete(id); else next.add(id); } else if (!sel.has(id)) next = new Set([id]);
      setSel(next);
      press.current = { kind: 'card', id, ids: next.has(id) ? [...next] : [id], x: e.clientX, y: e.clientY, from: toBoard(e) };
    } else {
      press.current = { kind: 'pan', x: e.clientX, y: e.clientY, cam, moved: false };
    }
    setHover(null);
  };
  const onMove = (e) => {
    const p = press.current;
    if (!p) return;
    if (p.kind === 'pan') {
      if (Math.abs(e.clientX - p.x) + Math.abs(e.clientY - p.y) > 3) p.moved = true;
      setCam({ ...p.cam, x: p.cam.x + e.clientX - p.x, y: p.cam.y + e.clientY - p.y });
    } else if (drag || Math.abs(e.clientX - p.x) + Math.abs(e.clientY - p.y) > 4) {
      const at = toBoard(e);
      setDrag({ ids: p.ids, from: p.from, at, over: regionAt(at) });
    }
  };
  const onUp = () => {
    const p = press.current;
    press.current = null;
    if (p?.kind === 'pan' && !p.moved) setSel(new Set());
    if (!drag) return;
    const target = drag.over ?? '_none';
    const moving = drag.ids.filter((id) => assign[id] !== target);
    setDrag(null);
    if (!moving.length) return;
    const before = assign;
    setAssign({ ...assign, ...Object.fromEntries(moving.map((id) => [id, target])) });
    setSel(new Set());
    setToast({ n: moving.length, target, undo: () => setAssign(before), key: Date.now() });
  };
  const onWheel = (e) => {
    if (!(e.ctrlKey || e.metaKey) || !cam) return;
    e.preventDefault();
    const r = stage.current.getBoundingClientRect();
    const px = e.clientX - r.left, py = e.clientY - r.top;
    const z = clamp(cam.z * Math.exp(-e.deltaY * 0.0022), 0.35, 2.6);
    setCam({ z, x: px - (px - cam.x) * (z / cam.z), y: py - (py - cam.y) * (z / cam.z) });
  };
  // a wheel listener that may cancel scrolling (React's are passive)
  const wheel = useRef(onWheel);
  wheel.current = onWheel;
  useEffect(() => {
    const el = stage.current;
    const on = (e) => wheel.current(e);
    el.addEventListener('wheel', on, { passive: false });
    return () => el.removeEventListener('wheel', on);
  }, []);
  const zoomBy = (k) => {
    const z = clamp(cam.z * k, 0.35, 2.6), cx0 = size.w / 2, cy0 = size.h / 2;
    flyTo({ z, x: cx0 - (cx0 - cam.x) * (z / cam.z), y: cy0 - (cy0 - cam.y) * (z / cam.z) });
  };

  // ------------------------------------------------------------------ find
  const q = query.trim().toLowerCase().replace(/\s+/g, '_');
  const matches = useMemo(() => (q ? files.filter((f) => f.tags.some((tg) => tg.tag.includes(q)) || f.name.toLowerCase().includes(q)).map((f) => f.id) : []), [q, files]);
  useEffect(() => {
    if (!matches.length || !cam) return;
    const c = L.cards[matches[0]];
    const z = Math.max(cam.z, 1.25);
    flyTo({ z, x: size.w / 2 - (c.x + CARD / 2) * z, y: size.h / 2 - (c.y + CARD / 2) * z });
  }, [matches.join()]);   // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    if (!toast) return undefined;
    const id = setTimeout(() => setToast(null), 5200);
    return () => clearTimeout(id);
  }, [toast]);

  // the table's dots keep their spacing whatever the zoom
  let dot = 24 * (cam?.z ?? 1);
  while (dot < 15) dot *= 2;
  while (dot > 30) dot /= 2;

  return (
    <Section id="board" chapter="organize" tone="day" className={s.section}>
      <Wrap><Head k="board" /></Wrap>
      <Wrap>
        <div ref={stage} className={s.stage} data-dragging={drag ? true : undefined} data-panning={press.current?.kind === 'pan' || undefined}
          onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={onUp}
          style={cam ? { backgroundSize: `${dot}px ${dot}px`, backgroundPosition: `${cam.x}px ${cam.y}px` } : undefined}>
          {near && cam && (
            <div className={cx(s.world, glide && s.glide)} style={{ transform: `translate(${cam.x}px, ${cam.y}px) scale(${cam.z})` }}>
              {L.regions.map((g) => (
                <div key={g.id} className={s.region} data-none={g.id === '_none' || undefined} data-over={drag?.over === g.id || undefined}
                  style={{ '--c': color[g.id] ?? 'var(--ink-3)', transform: `translate(${g.x}px, ${g.y}px)`, width: g.w, height: g.h }}>
                  <div className={s.regionHead}><i />{nameOf(g.id)}<span className="num">{g.count}</span></div>
                </div>
              ))}
              {files.map((f) => {
                const c = L.cards[f.id];
                const dragged = drag?.ids.includes(f.id);
                const k = dragged ? drag.ids.indexOf(f.id) : 0;
                const x = dragged ? c.x + drag.at.x - drag.from.x + k * 5 : c.x, y = dragged ? c.y + drag.at.y - drag.from.y + k * 4 : c.y;
                return (
                  <div key={f.id} data-card={f.id} className={s.card}
                    data-sel={sel.has(f.id) || undefined} data-drag={dragged || undefined}
                    data-match={q ? (matches.includes(f.id) ? 'yes' : 'no') : undefined}
                    style={{ transform: `translate(${x}px, ${y}px) rotate(${sel.has(f.id) || dragged ? TILT(f.id) : 0}deg)`, zIndex: dragged ? 20 + k : undefined }}
                    onPointerEnter={(e) => { if (!press.current) { const r = e.currentTarget.getBoundingClientRect(); setHover({ f, r }); } }}
                    onPointerLeave={() => setHover(null)}>
                    <img src={srcOf(f)} alt="" draggable={false} loading="lazy" decoding="async" />
                  </div>
                );
              })}
            </div>
          )}

          {/* the board's own panels */}
          <div className={s.bar} data-chrome>
            <span className={s.barBtn}><Icon name="arrow-left" size={16} /></span>
            <i />
            <span className={s.barBtn}><Icon name="list" size={16} />{t('board.list')}</span>
            <span className={s.barBtn}><span className={s.dots}>{CONFIGS.tone.groups.slice(0, 3).map((g) => <b key={g.id} style={{ background: g.color }} />)}</span>{t('data.configs.tone')}<Icon name="chevron-down" size={14} /></span>
            <span className={s.barBtn}><Icon name="plus" size={16} /></span>
            <button type="button" className={s.barBtn} onClick={() => { setAssign(Object.fromEntries(files.map((f) => [f.id, CONFIGS.tone.of(f) ?? '_none']))); flyTo(fit()); }}>
              <Icon name="whiteboard" size={16} />{t('board.arrange')}
            </button>
          </div>
          <label className={s.find} data-chrome>
            <Icon name="search" size={15} />
            <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('board.find')} onKeyDown={(e) => e.key === 'Escape' && setQuery('')} />
            {q ? <span className={s.found}>{matches.length ? t('board.found', { n: matches.length }) : t('board.none')}</span> : <kbd>Ctrl F</kbd>}
          </label>
          {cam && <Minimap L={L} cam={cam} size={size} color={color} onGo={(p) => flyTo({ ...cam, x: size.w / 2 - p.x * cam.z, y: size.h / 2 - p.y * cam.z })} label={t('board.map')} />}
          <div className={s.zoom} data-chrome>
            <button type="button" onClick={() => zoomBy(1 / 1.25)} aria-label={t('board.zoomOut')}><Icon name="minus" size={15} /></button>
            <span className="num">{cam ? Math.round(cam.z * 100) : 100}%</span>
            <button type="button" onClick={() => zoomBy(1.25)} aria-label={t('board.zoomIn')}><Icon name="plus" size={15} /></button>
            <button type="button" onClick={() => flyTo(fit())} aria-label={t('board.fit')} title={t('board.fit')}><Icon name="fit" size={15} /></button>
          </div>
          <ul className={s.hints} data-gone={hinted || undefined} data-chrome>
            <li><Icon name="drag-drop" size={14} />{t('board.hints.move')}</li>
            <li><Icon name="expand" size={14} />{t('board.hints.pan')}</li>
            <li><Icon name="zoom-in" size={14} />{t('board.hints.zoom')}</li>
          </ul>
          {toast && (
            <div key={toast.key} className={s.toast} data-chrome>
              <Icon name="check-circle" size={16} />
              <span>{toast.target === '_none' ? t('board.left', { n: toast.n }) : t('board.moved', { n: toast.n, name: nameOf(toast.target) })}</span>
              <button type="button" onClick={() => { toast.undo(); setToast(null); }}><Icon name="undo" size={14} />{t('board.undo')}</button>
            </div>
          )}
        </div>
        {hover && !drag && <Preview f={hover.f} r={hover.r} />}
      </Wrap>
    </Section>
  );
}

/** The whole board small, the view as a frame on it: press or drag to go there. */
function Minimap({ L, cam, size, color, onGo, label }) {
  const W = 190, H = 112, pad = 10;
  const m = Math.min((W - 2 * pad) / L.w, (H - 2 * pad) / L.h);
  const ox = (W - L.w * m) / 2, oy = (H - L.h * m) / 2;
  const view = { x: ox + (-cam.x / cam.z) * m, y: oy + (-cam.y / cam.z) * m, w: (size.w / cam.z) * m, h: (size.h / cam.z) * m };
  const go = (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    onGo({ x: (e.clientX - r.left - ox) / m, y: (e.clientY - r.top - oy) / m });
  };
  return (
    <div className={s.map} data-chrome title={label} onPointerDown={(e) => { e.currentTarget.setPointerCapture(e.pointerId); go(e); }} onPointerMove={(e) => e.buttons && go(e)}>
      <svg width={W} height={H}>
        {L.regions.map((g) => <rect key={g.id} x={ox + g.x * m} y={oy + g.y * m} width={g.w * m} height={g.h * m} rx="2" fill={color[g.id] ?? 'currentColor'} opacity={g.id === '_none' ? 0.15 : 0.5} />)}
        <rect x={view.x} y={view.y} width={view.w} height={view.h} rx="3" className={s.mapView} />
      </svg>
    </div>
  );
}

/** Hovering a card: the picture at its own proportions. */
function Preview({ f, r }) {
  const long = 230, k = long / Math.max(f.w, f.h), w = f.w * k, h = f.h * k;
  const right = r.right + 14 + w < innerWidth;
  return (
    <div className={s.preview} style={{ left: right ? r.right + 14 : r.left - 14 - w, top: clamp(r.top + r.height / 2 - h / 2, 70, innerHeight - h - 16), width: w, height: h }}>
      <img src={srcOf(f)} alt="" />
    </div>
  );
}
