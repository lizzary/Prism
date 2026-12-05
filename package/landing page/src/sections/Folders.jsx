// Why Prism: the same twelve collections, first as a file manager sees them (a yellow icon each), then as Prism
// shows them (each group's cover, its name and size). Every item glides from one view to the other; the switch
// turns by itself the first time the window comes into view.
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Segmented } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { LogoMark } from '../icons/Logo.jsx';
import { GROUPS, coverOf, coverRatio, filesOf, srcOf } from '../gallery/library.js';
import { justify } from '../lib/justify.js';
import { useInView, useReducedMotion } from '../lib/hooks.js';
import s from './Folders.module.css';

const FOLDER = { w: 92, h: 74, label: 40 };

/** A plain folder, the way a file manager draws one. */
function FolderIcon() {
  return (
    <svg viewBox="0 0 92 74" className={s.folderSvg} aria-hidden="true">
      <path d="M4 12a6 6 0 0 1 6-6h22l8 8h42a6 6 0 0 1 6 6v6H4Z" fill="#e2b04a" />
      <path d="M4 22a5 5 0 0 1 5-5h74a5 5 0 0 1 5 5v42a6 6 0 0 1-6 6H10a6 6 0 0 1-6-6Z" fill="#f2c763" />
      <path d="M4 26h84" stroke="#f8dc93" strokeWidth="2" />
    </svg>
  );
}

function layoutFolders(width) {
  const cols = Math.max(3, Math.min(6, Math.floor(width / 150)));
  const cell = width / cols;
  return {
    height: Math.ceil(GROUPS.length / cols) * (FOLDER.h + FOLDER.label + 34) + 8,
    items: GROUPS.map((g, i) => ({
      x: (i % cols) * cell + (cell - FOLDER.w) / 2,
      y: Math.floor(i / cols) * (FOLDER.h + FOLDER.label + 34) + 18,
      w: FOLDER.w, h: FOLDER.h,
    })),
  };
}

function layoutWall(width) {
  const gap = width < 640 ? 10 : 16, meta = 46;
  // a target near a sixth of the width fills every row with these covers, the last one included
  const rows = justify(GROUPS.map((g) => ({ id: g.key, ratio: coverRatio(g) })), { width, target: Math.max(110, Math.min(230, width * 0.172)), gap, minRatio: 0.62, maxRatio: 2.3 });
  const items = {};
  let y = 4;
  for (const row of rows) {
    let x = 0;
    for (const it of row.items) { items[it.id] = { x, y, w: it.width, h: row.height }; x += it.width + gap; }
    y += row.height + meta + 8;
  }
  return { height: y, items: GROUPS.map((g) => items[g.key]) };
}

export function Folders() {
  const { t } = useT();
  const [mode, setMode] = useState('folders');
  const stage = useRef(null);
  const [width, setWidth] = useState(1000);
  const seen = useInView(stage, { rootMargin: '0px 0px -30% 0px', once: true });
  const reduce = useReducedMotion();
  const touched = useRef(false);

  useLayoutEffect(() => {
    const ro = new ResizeObserver(([e]) => setWidth(Math.round(e.contentRect.width)));
    ro.observe(stage.current);
    return () => ro.disconnect();
  }, []);
  // the first time it is seen, it shows the difference by itself
  useEffect(() => {
    if (!seen || touched.current) return undefined;
    const id = setTimeout(() => { if (!touched.current) setMode('prism'); }, reduce ? 0 : 1100);
    return () => clearTimeout(id);
  }, [seen, reduce]);

  const L = useMemo(() => (mode === 'prism' ? layoutWall(width) : layoutFolders(width)), [mode, width]);
  const choose = (m) => { touched.current = true; setMode(m); };

  return (
    <Section id="why" chapter="why" tone="night" className={s.section}>
      <Wrap>
        <Head k="folders" />
        <div className={s.switch}>
          <Segmented value={mode} onChange={choose} label={t('folders.kicker')}
            options={[{ value: 'folders', label: t('folders.modes.folders'), icon: 'folder' }, { value: 'prism', label: t('folders.modes.prism'), icon: 'gallery' }]} />
        </div>
        <div className={s.window} data-mode={mode}>
          <div className={s.chrome}>
            <div className={s.explorer} aria-hidden={mode === 'prism'}>
              <span className={s.navBtns}><Icon name="arrow-left" size={15} /><Icon name="arrow-right" size={15} /></span>
              <span className={s.path}>
                <Icon name="folder" size={15} />
                {t('folders.path').map((p, i) => <span key={i}>{i > 0 && <Icon name="chevron-right" size={12} />}{p}</span>)}
              </span>
              <span className={s.count}>{t('folders.items', { n: GROUPS.length })}</span>
            </div>
            <div className={s.prismBar} aria-hidden={mode === 'folders'}>
              <span className={s.brand}><LogoMark size={20} /><b>Prism</b></span>
              <span className={s.groupsTitle}>{t('app.groups')}<em>{GROUPS.length}</em></span>
              <span className={s.searchMini}><Icon name="search" size={14} />{t('app.findGroup')}</span>
            </div>
          </div>
          <div ref={stage} className={s.body} style={{ height: L.height }}>
            {GROUPS.map((g, i) => <Item key={g.key} g={g} box={L.items[i]} i={i} mode={mode} name={t(`data.groups.${g.key}`)} files={t('app.files', { n: g.count })} />)}
          </div>
        </div>
      </Wrap>
    </Section>
  );
}

/** One collection: a folder, or a group's cover — moving the pointer across a cover leafs through its pictures. */
function Item({ g, box, i, mode, name, files }) {
  const [leaf, setLeaf] = useState(-1);
  const pages = useMemo(() => filesOf(g.key).slice(0, 4), [g.key]);
  const onMove = (e) => {
    if (mode !== 'prism') return;
    const r = e.currentTarget.getBoundingClientRect();
    setLeaf(Math.min(pages.length - 1, Math.floor(((e.clientX - r.left) / r.width) * pages.length)));
  };
  const src = leaf >= 0 ? srcOf(pages[leaf]) : coverOf(g);
  return (
    <div className={s.item} style={{ '--x': `${box.x}px`, '--y': `${box.y}px`, '--w': `${box.w}px`, '--h': `${box.h}px`, '--i': i }}>
      <div className={s.visual} onPointerMove={onMove} onPointerLeave={() => setLeaf(-1)}>
        <img src={src} alt="" className={s.cover} loading="lazy" decoding="async" />
        {mode === 'prism' && leaf >= 0 && <span className={s.ticks}>{pages.map((p, k) => <i key={p.id} data-on={k === leaf || undefined} />)}</span>}
        <FolderIcon />
      </div>
      <div className={s.label}>
        <b>{name}</b>
        <small>{files}</small>
      </div>
    </div>
  );
}
