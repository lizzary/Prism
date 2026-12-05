// Groups and colour groups: a group's page from the app, with its own toolbar. Switch the set of colour groups (by
// tone, by rating), their layout, how many files each shows, the size and proportions of the tiles — every tile
// moves from where it was to where it now belongs. A colour group can be folded, or opened in full.
import { useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Segmented } from '../components/controls.jsx';
import { Reveal } from '../components/Reveal.jsx';
import { Icon } from '../icons/Icon.jsx';
import { CONFIGS, filesOf, srcOf, formatBytes } from '../gallery/library.js';
import { layoutGroupPage } from './organizeLayout.js';
import { cx, useInView } from '../lib/hooks.js';
import s from './Organize.module.css';

const PER_ROW = { 1: 10, 2: 8, 3: 6, 4: 4, 5: 2 };
const LIMIT = 4;

export function Organize() {
  const { t, zh } = useT();
  const files = useMemo(() => filesOf('starry'), []);
  const [config, setConfig] = useState('tone');
  const [layout, setLayout] = useState('single');
  const [tier, setTier] = useState(2);
  const [square, setSquare] = useState(false);
  const [limited, setLimited] = useState(false);
  const [open, setOpen] = useState(() => new Set());
  const [folded, setFolded] = useState(() => new Set());
  const box = useRef(null);
  const [width, setWidth] = useState(1200);
  const near = useInView(box, { rootMargin: '800px 0px', once: true });

  useLayoutEffect(() => {
    const ro = new ResizeObserver(([e]) => { const w = Math.round(e.contentRect.width); if (w > 0) setWidth(w); });
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);

  const C = CONFIGS[config];
  const sections = useMemo(() => {
    const list = C.groups.map((g) => ({ id: g.id, color: g.color, files: files.filter((f) => C.of(f) === g.id).map((f) => f.id) }));
    const rest = files.filter((f) => C.of(f) == null).map((f) => f.id);
    if (rest.length) list.push({ id: '_none', color: null, files: rest });
    return list;
  }, [C, files]);
  const perRow = Math.max(2, Math.min(PER_ROW[tier], Math.round(PER_ROW[tier] * width / 1180)));
  const L = useMemo(() => layoutGroupPage({
    width, layout, square, perRow, sections, limit: limited ? LIMIT : 0, open, folded,
    files: files.map((f) => ({ id: f.id, ratio: f.w / f.h })),
  }), [width, layout, square, perRow, sections, limited, open, folded, files]);

  const nameOf = (id) => (id === '_none' ? t('organize.noColor') : t(`data.${config}.${id}`));
  const toggle = (set, setter, id) => setter((old) => { const n = new Set(old); if (n.has(id)) n.delete(id); else n.add(id); return n; });
  const bytes = files.reduce((a, f) => a + f.bytes, 0);
  const swatch = Object.fromEntries(sections.map((sec) => [sec.id, sec.color]));

  return (
    <Section id="organize" tone="day" className={s.section}>
      <Wrap>
        <div className={s.top}>
          <Head k="organize" />
          <Reveal as="ul" className={s.points}>
            {t('organize.points').map((p, i) => (
              <li key={i} className="r" style={{ '--i': i + 2 }}><Icon name={['drag-drop', 'limit', 'fold-all'][i]} size={18} />{p}</li>
            ))}
          </Reveal>
        </div>

        <div className={s.page}>
          <header className={s.head}>
            <div>
              <h3>{t('data.groups.starry')}</h3>
              <p className="num">{t('organize.summary', { files: files.length, size: formatBytes(bytes, zh) })}</p>
            </div>
            <ul className={s.strip} aria-label={t('organize.config')}>
              {sections.map((sec) => (
                <li key={sec.id} style={{ '--c': sec.color ?? 'var(--ink-4)' }}><i />{nameOf(sec.id)}<span className="num">{sec.files.length}</span></li>
              ))}
            </ul>
          </header>

          <div className={s.toolbar}>
            <Segmented size="sm" label={t('organize.config')} value={config} onChange={(v) => { setConfig(v); setOpen(new Set()); setFolded(new Set()); }}
              options={[{ value: 'tone', label: t('data.configs.tone'), icon: 'swatches' }, { value: 'rating', label: t('data.configs.rating'), icon: 'star' }]} />
            <Segmented size="sm" iconOnly label={t('organize.layout')} value={layout} onChange={setLayout}
              options={[{ value: 'single', label: t('organize.layouts.single'), icon: 'cols-1' }, { value: 'double', label: t('organize.layouts.double'), icon: 'cols-2' }, { value: 'mixed', label: t('organize.layouts.mixed'), icon: 'layout-mixed' }]} />
            <Segmented size="sm" label={t('organize.limit.label')} value={limited ? 'some' : 'all'} onChange={(v) => { setLimited(v === 'some'); setOpen(new Set()); }}
              options={[{ value: 'all', label: t('organize.limit.all') }, { value: 'some', label: t('organize.limit.each', { n: LIMIT }) }]} />
            <span className={s.spacer} />
            <label className={s.size} title={t('organize.perRow', { n: perRow })}>
              <button type="button" aria-label={t('organize.smaller')} onClick={() => setTier((v) => Math.max(1, v - 1))}><Icon name="size-small" size={16} /></button>
              <input type="range" min="1" max="5" step="1" value={tier} onChange={(e) => setTier(Number(e.target.value))} aria-label={t('organize.size')} style={{ '--p': (tier - 1) / 4 }} />
              <button type="button" aria-label={t('organize.larger')} onClick={() => setTier((v) => Math.min(5, v + 1))}><Icon name="size-large" size={16} /></button>
            </label>
            <Segmented size="sm" iconOnly label={t('organize.ratio.label')} value={square ? 'square' : 'natural'} onChange={(v) => setSquare(v === 'square')}
              options={[{ value: 'natural', label: t('organize.ratio.natural'), icon: 'ratio-natural' }, { value: 'square', label: t('organize.ratio.square'), icon: 'ratio-square' }]} />
          </div>

          <div ref={box} className={s.files} data-layout={layout} style={{ height: L.height }}>
            {near && L.regions.map((r) => {
              const color = swatch[r.section];
              return (
                <div key={r.key} className={cx(s.region, r.kind === 'run' && s.run)} data-open={r.open || undefined} data-cont={r.cont || undefined}
                  data-none={!color || undefined}
                  style={{ '--c': color ?? 'var(--ink-3)', transform: `translate(${r.x}px, ${r.y}px)`, width: r.w, height: r.h }}>
                  <div className={s.title}>
                    {r.cont ? <Icon name="wrap" size={13} className={s.wrapIcon} /> : <i className={s.dot} />}
                    <b title={r.cont ? `${nameOf(r.section)} · ${t('organize.continued')}` : nameOf(r.section)}>{nameOf(r.section)}</b>
                    {!r.cont && <span className={s.count}>{sections.find((x) => x.id === r.section)?.files.length}</span>}
                    {!r.cont && !r.folded && limited && (r.more > 0 || open.has(r.section)) && (
                      <button type="button" className={s.more} onClick={() => toggle(open, setOpen, r.section)}>
                        {open.has(r.section) ? t('organize.showLess', { n: LIMIT }) : `+${r.more}`}
                      </button>
                    )}
                    {r.kind === 'block' && (
                      <button type="button" className={s.fold} data-folded={r.folded || undefined} onClick={() => toggle(folded, setFolded, r.section)}
                        aria-label={r.folded ? t('organize.unfold') : t('organize.fold')} title={r.folded ? t('organize.unfold') : t('organize.fold')}>
                        <Icon name="chevron-down" size={16} />
                      </button>
                    )}
                    {r.kind === 'block' && r.folded && (
                      <span className={s.fan}>
                        {sections.find((x) => x.id === r.section)?.files.slice(0, 3).map((id, k) => <img key={id} src={srcOf(files.find((f) => f.id === id))} alt="" style={{ '--k': k }} />)}
                      </span>
                    )}
                  </div>
                </div>
              );
            })}
            {near && files.map((f) => {
              const p = L.tiles[f.id];
              if (!p) return null;
              return (
                <div key={f.id} className={s.tile} data-hidden={p.hidden || undefined}
                  style={{ transform: `translate(${p.x}px, ${p.y}px)`, width: p.w, height: p.h }}>
                  <img src={srcOf(f)} alt="" loading="lazy" decoding="async" />
                </div>
              );
            })}
          </div>
        </div>
      </Wrap>
    </Section>
  );
}
