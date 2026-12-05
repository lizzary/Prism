// The lightbox: always night. The picture as large as it fits, a glow of its own colours around it, and beside it
// everything Prism knows about the file. A slideshow runs while the room is on screen (each picture rising out of the
// dark and slowly drawing nearer, a thread of light counting down); arrows, keys, double-click to zoom and drag
// to look around, as in the app.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Icon } from '../icons/Icon.jsx';
import { CONFIGS, GROUP, filesOf, srcOf, formatBytes } from '../gallery/library.js';
import { cx, useInView, useReducedMotion, clamp } from '../lib/hooks.js';
import s from './Look.module.css';

const SLIDE_MS = 5200;
const PICKS = [['starry', 4], ['chara', 1], ['land', 2], ['starry', 9], ['chara', 7], ['cats', 3], ['starry', 0], ['seaside', 2], ['chara', 4]];
const RATIOS = [[1, 1], [4, 3], [3, 4], [3, 2], [2, 3], [16, 9], [9, 16], [7, 4], [4, 7], [21, 9], [7, 10]];

function ratioName(w, h) {
  const r = w / h;
  const best = RATIOS.map(([a, b]) => ({ a, b, d: Math.abs(Math.log(r / (a / b))) })).sort((x, y) => x.d - y.d)[0];
  return best.d < 0.035 ? `${best.a}:${best.b}` : `${w}:${h}`;
}

export function Look() {
  const { t, lang, zh } = useT();
  const pics = useMemo(() => PICKS.map(([g, i]) => filesOf(g)[i]), []);
  const [at, setAt] = useState(0);
  const [playing, setPlaying] = useState(true);
  const [zoom, setZoom] = useState(1);
  const [pan, setPan] = useState({ x: 0, y: 0 });
  const [prev, setPrev] = useState(null);
  const room = useRef(null);
  const onScreen = useInView(room, { threshold: 0.35 });
  const reduce = useReducedMotion();
  const f = pics[at];
  const running = playing && onScreen && zoom === 1 && !reduce;

  const go = (d) => {
    setPrev(at);
    setAt((i) => (i + d + pics.length) % pics.length);
    setZoom(1); setPan({ x: 0, y: 0 });
  };
  useEffect(() => {
    if (!running) return undefined;
    const id = setTimeout(() => go(1), SLIDE_MS);
    return () => clearTimeout(id);
  }, [running, at]);   // eslint-disable-line react-hooks/exhaustive-deps

  const onKey = (e) => {
    if (e.key === 'ArrowRight') { go(1); e.preventDefault(); }
    else if (e.key === 'ArrowLeft') { go(-1); e.preventDefault(); }
    else if (e.key === ' ') { setPlaying((p) => !p); e.preventDefault(); }
  };
  // double-click zooms in at that point (and back); dragging looks around while zoomed
  const stage = useRef(null);
  const drag = useRef(null);
  const onDouble = (e) => {
    if (zoom > 1) { setZoom(1); setPan({ x: 0, y: 0 }); return; }
    const r = stage.current.getBoundingClientRect();
    setZoom(2.2);
    setPan({ x: -(e.clientX - r.left - r.width / 2) * 1.2, y: -(e.clientY - r.top - r.height / 2) * 1.2 });
  };
  const onDown = (e) => { if (zoom > 1) { drag.current = { x: e.clientX, y: e.clientY, p: pan }; e.currentTarget.setPointerCapture(e.pointerId); } };
  const onMove = (e) => {
    const d = drag.current;
    if (!d) return;
    const r = stage.current.getBoundingClientRect(), lim = (zoom - 1) * 0.5;
    setPan({ x: clamp(d.p.x + e.clientX - d.x, -r.width * lim, r.width * lim), y: clamp(d.p.y + e.clientY - d.y, -r.height * lim, r.height * lim) });
  };
  const onUp = () => { drag.current = null; };

  return (
    <Section id="look" tone="night" className={s.section}>
      <Wrap><Head k="look" /></Wrap>
      <div ref={room} className={s.room} tabIndex={0} onKeyDown={onKey} aria-roledescription="lightbox" aria-label={t('look.kicker')}>
        {/* the glow: the picture itself, blurred into the dark, cross-fading as pictures change */}
        <div className={s.glow} aria-hidden="true">
          {prev != null && prev !== at && <img key={`p${prev}`} src={srcOf(pics[prev])} alt="" className={s.glowOut} />}
          <img key={`g${at}`} src={srcOf(f)} alt="" className={s.glowIn} />
        </div>
        <div className={s.vignette} aria-hidden="true" />

        <div className={s.body}>
          <div ref={stage} className={s.stage} onDoubleClick={onDouble} onPointerDown={onDown} onPointerMove={onMove} onPointerUp={onUp} onPointerCancel={onUp}
            data-zoomed={zoom > 1 || undefined}>
            <div className={s.frame} style={{ transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})` }}>
              <img key={at} src={srcOf(f)} alt="" className={cx(s.picture, running && s.drawNear)} style={{ aspectRatio: `${f.w} / ${f.h}`, '--slide': `${SLIDE_MS}ms` }} draggable={false} />
            </div>
            <button type="button" className={cx(s.arrow, s.left)} onClick={() => go(-1)} aria-label={t('look.prev')}><Icon name="chevron-left" size={22} /></button>
            <button type="button" className={cx(s.arrow, s.right)} onClick={() => go(1)} aria-label={t('look.next')}><Icon name="chevron-right" size={22} /></button>
            <div className={s.controls}>
              <span className={s.position}>{at + 1} / {pics.length}</span>
              <button type="button" onClick={() => setPlaying((p) => !p)} aria-label={playing ? t('look.pause') : t('look.slideshow')} title={playing ? t('look.pause') : t('look.slideshow')}>
                <Icon name={playing ? 'pause' : 'slideshow'} size={17} />
              </button>
              <span className={s.zoom}>
                <Icon name="zoom-out" size={15} />
                <input type="range" min="1" max="3" step="0.05" value={zoom} aria-label={t('look.zoom')} style={{ '--p': (zoom - 1) / 2 }}
                  onChange={(e) => { const z = Number(e.target.value); setZoom(z); if (z === 1) setPan({ x: 0, y: 0 }); }} />
                <button type="button" onClick={() => { setZoom(1); setPan({ x: 0, y: 0 }); }} aria-label={t('look.fit')} title={t('look.fit')}><Icon name="fit" size={15} /></button>
              </span>
            </div>
          </div>
          <Details f={f} t={t} lang={lang} zh={zh} />
        </div>
        {/* the slideshow's thread of light */}
        <div className={s.progress} aria-hidden="true"><i key={`${at}-${running}`} data-run={running || undefined} style={{ '--slide': `${SLIDE_MS}ms` }} /></div>
      </div>
    </Section>
  );
}

function Details({ f, t, lang, zh }) {
  const g = GROUP[f.group];
  const tone = f.group === 'starry' ? CONFIGS.tone.groups.find((c) => c.id === CONFIGS.tone.of(f)) : null;
  const fmt = new Intl.DateTimeFormat(lang, { year: 'numeric', month: 'long', day: 'numeric', hour: '2-digit', minute: '2-digit' });
  const day = (d) => fmt.format(new Date(Date.UTC(2026, 11, 4, 21, 40) - d * 86400e3));
  const users = f.user.map((k) => t('data.userTags')[k]);
  const c = f.comfy;
  return (
    <aside className={s.details} key={f.id}>
      <header className={s.dHead}>
        <h3>{f.name}<span>.{f.ext}</span></h3>
        <p><Icon name="image" size={14} />{t('look.kind')} · {ratioName(f.w, f.h)}</p>
      </header>
      <dl className={s.rows}>
        <dt>{t('look.d.group')}</dt><dd>{t(`data.groups.${g.key}`)}</dd>
        {tone && <><dt>{t('look.d.color')}</dt><dd><i className={s.swatch} style={{ background: tone.color }} />{t(`data.tone.${tone.id}`)}</dd></>}
        <dt>{t('look.d.resolution')}</dt><dd className="num">{f.w} × {f.h}</dd>
        <dt>{t('look.d.size')}</dt><dd className="num">{formatBytes(f.bytes, zh)}</dd>
        <dt>{t('look.d.created')}</dt><dd>{day(f.created + 0.6)}</dd>
        <dt>{t('look.d.imported')}</dt><dd>{day(f.created)}</dd>
      </dl>
      <section className={s.block}>
        <h4>{t('look.d.tags')}<span className="num">{f.tags.length + users.length}</span></h4>
        <ul className={s.tags}>
          {users.map((u) => <li key={u} className={s.mine} title={t('look.d.mine')}><Icon name="edit" size={11} />{u}</li>)}
          {f.tags.slice(0, 14).map((tg) => (
            <li key={tg.tag} title={t('look.d.sure', { n: Math.round(tg.score * 100) })}>{tg.tag}<i style={{ '--s': tg.score }} /></li>
          ))}
        </ul>
      </section>
      {f.note != null && (
        <section className={s.block}>
          <h4>{t('look.d.note')}</h4>
          <p className={s.note}>{t('data.notes')[f.note]}</p>
        </section>
      )}
      {c && (
        <section className={cx(s.block, s.comfy)}>
          <h4>ComfyUI</h4>
          <dl className={s.rows}>
            <dt>{t('look.d.model')}</dt><dd className={s.mono}>{c.model}</dd>
            <dt>{t('look.d.seed')}</dt><dd className={cx('num', s.seed)}>{c.seed}<Icon name="copy" size={13} /></dd>
            <dt>{t('look.d.sampler')}</dt><dd>{c.sampler}</dd>
            <dt>{t('look.d.scheduler')}</dt><dd>{c.scheduler}</dd>
            <dt>{t('look.d.steps')}</dt><dd className="num">{c.steps}</dd>
            <dt>{t('look.d.cfg')}</dt><dd className="num">{c.cfg}</dd>
            <dt>{t('look.d.denoise')}</dt><dd className="num">{c.denoise}</dd>
          </dl>
          <p className={s.promptLabel}>{t('look.d.positive')}</p>
          <p className={s.prompt}>{c.positive}</p>
          <p className={s.promptLabel}>{t('look.d.negative')}</p>
          <p className={cx(s.prompt, s.negative)}>{c.negative}</p>
        </section>
      )}
    </aside>
  );
}
