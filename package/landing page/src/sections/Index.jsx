// Indexing: the Prism mark, drawn large. Starlight — the gallery's files — comes in from the left; the prism lets it
// out as three rays, one for each kind of index, and each ray runs on as that kind's measure: lit as far as files
// are up to date, striped where they are outdated, dark where they are not indexed yet. "Index" sends a spark down
// each ray in turn while the dark part fills with light.
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Button } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { GROUPS } from '../gallery/library.js';
import { cx, useReducedMotion } from '../lib/hooks.js';
import s from './Index.module.css';

const TOTAL = GROUPS.reduce((a, g) => a + g.count, 0);
const NEW = 127;                     // uploaded since the last index
const KINDS = [
  { id: 'tagging', ray: 'var(--ray-tag)', icon: 'tag', stale: 0, missing: NEW },
  { id: 'embedding', ray: 'var(--ray-look)', icon: 'image-search', stale: 154, missing: NEW },   // a new image model: the old vectors are outdated
  { id: 'metadata', ray: 'var(--ray-meta)', icon: 'prompt-plus', stale: 0, missing: NEW },
];
const WAITING = NEW + KINDS[1].stale;
const H = 330;
const ROWS = [96, 176, 256];
const P = { ax: 156, ay: 60, lx: 70, rx: 242, by: 268 };       // the prism: apex, base from lx to rx
const onLeft = (t) => [P.ax - (P.ax - P.lx) * t, P.ay + (P.by - P.ay) * t];
const onRight = (t) => [P.ax + (P.rx - P.ax) * t, P.ay + (P.by - P.ay) * t];
const ENTRY = onLeft(0.6);
const EXITS = [onRight(0.4), onRight(0.5), onRight(0.6)];
const X0 = 380;

export function Index() {
  const { t } = useT();
  const box = useRef(null);
  const [w, setW] = useState(1200);
  const [done, setDone] = useState([0, 0, 0]);       // how many of each kind's waiting files are now done
  const [run, setRun] = useState(null);              // { k: kind index, at: start }
  const [rule, setRule] = useState(10);
  const reduce = useReducedMotion();
  useLayoutEffect(() => {
    const ro = new ResizeObserver(([e]) => { const v = Math.round(e.contentRect.width); if (v > 0) setW(v); });
    ro.observe(box.current);
    return () => ro.disconnect();
  }, []);

  // the work: one kind after another, the count climbing
  useEffect(() => {
    if (!run) return undefined;
    let raf = 0;
    const need = KINDS[run.k].stale + KINDS[run.k].missing;
    const ms = reduce ? 1 : 1700 + need * 4;
    const step = (now) => {
      const p = Math.min(1, (now - run.at) / ms);
      setDone((d) => d.map((v, i) => (i === run.k ? Math.round(need * p) : v)));
      if (p < 1) raf = requestAnimationFrame(step);
      else setRun(run.k < 2 ? { k: run.k + 1, at: performance.now() } : null);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [run, reduce]);

  const MINW = 820, lw = Math.max(w, MINW), k = w / lw;
  // scaled far down, the words on the measures would be too small to read: they go in a list under the drawing
  const compact = k < 0.8;
  const x1 = lw - 16;
  const len = x1 - X0;
  const finished = done.every((v, i) => v === KINDS[i].stale + KINDS[i].missing);
  // new files wait until every kind has them; outdated image vectors only for the image index (done covers those first)
  const newWaiting = Math.max(...KINDS.map((k, i) => k.missing - Math.max(0, done[i] - k.stale)));
  const waiting = newWaiting + Math.max(0, KINDS[1].stale - done[1]);
  const rayPath = (k) => {
    const [ex, ey] = EXITS[k];
    return `M${ex} ${ey}C${ex + 60} ${ey + (k - 1) * 22} ${X0 - 80} ${ROWS[k]} ${X0} ${ROWS[k]}`;
  };

  return (
    <Section id="index" chapter="find" tone="night" className={s.section}>
      <Wrap>
        <Head k="index" />
        <div ref={box} className={s.band} data-running={run ? true : undefined} style={{ height: H * k }}>
          <div className={s.scaled} style={{ width: lw, transform: k < 1 ? `scale(${k})` : undefined }}>
          {/* three layers: the glow, moved by the compositor; the drawing, painted again only when the numbers change;
              and the light that moves, in a small SVG of its own with no filters, so its every frame is cheap */}
          <div className={s.prismGlow} style={{ left: P.ax - 150, top: (P.ay + P.by) / 2 + 20 - 150 }} aria-hidden="true" />
          <svg width={lw} height={H} viewBox={`0 0 ${lw} ${H}`} className={s.svg} aria-hidden="true">
            <defs>
              <linearGradient id="ix-beam" x1="0" x2={ENTRY[0]} y1="0" y2="0" gradientUnits="userSpaceOnUse">
                <stop offset="0" stopColor="#f6f0de" stopOpacity="0" />
                <stop offset="1" stopColor="#f6f0de" stopOpacity="0.95" />
              </linearGradient>
              <radialGradient id="ix-glow"><stop offset="0" stopColor="#e9c460" stopOpacity=".35" /><stop offset="1" stopColor="#e9c460" stopOpacity="0" /></radialGradient>
              <pattern id="ix-stale" width="8" height="8" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
                <rect width="8" height="8" fill="rgba(220,143,132,.12)" /><rect width="3.2" height="8" fill="rgba(220,143,132,.55)" />
              </pattern>
              <filter id="ix-soft" x="-20%" y="-200%" width="140%" height="500%" filterUnits="userSpaceOnUse"><feGaussianBlur stdDeviation="5" /></filter>
            </defs>
            {/* starlight in: the gallery's files (their travelling light is drawn on its own, above) */}
            <path d={`M0 ${ENTRY[1] + 46}L${ENTRY[0]} ${ENTRY[1]}`} stroke="url(#ix-beam)" strokeWidth="2.4" strokeLinecap="round" />
            <path d={`M${ENTRY[0]} ${ENTRY[1]}L${EXITS[1][0]} ${EXITS[1][1]}`} stroke="#f6f0de" strokeOpacity=".35" strokeWidth="1.4" />
            {/* the three rays out, each running on into its measure */}
            {KINDS.map((k, i) => <path key={k.id} d={rayPath(i)} fill="none" stroke={k.ray} strokeWidth="3" strokeLinecap="round" className={s.ray} style={{ '--ray': k.ray }} />)}
            {KINDS.map((k, i) => {
              const need = k.stale + k.missing, ok = TOTAL - need + done[i];
              const okW = (ok / TOTAL) * len, staleLeft = Math.max(0, k.stale - done[i]);
              const staleW = (staleLeft / TOTAL) * len;
              const y = ROWS[i];
              return (
                <g key={k.id}>
                  <rect x={X0} y={y - 2} width={len} height="4" rx="2" fill="rgba(232,227,214,.09)" />
                  <rect x={X0} y={y - 3} width={okW} height="6" rx="3" fill={k.ray} filter="url(#ix-soft)" opacity=".55" />
                  <rect x={X0} y={y - 2} width={okW} height="4" rx="2" fill={k.ray} />
                  {staleW > 0 && <rect x={X0 + okW + 2} y={y - 4} width={Math.max(0, staleW - 2)} height="8" rx="2" fill="url(#ix-stale)" />}

                </g>
              );
            })}
            {/* the prism, as in the mark: a darker face on the right */}
            <path d={`M${P.ax} ${P.ay}L${P.rx} ${P.by}H${P.lx}Z`} fill="#16203f" stroke="#f6f0de" strokeWidth="2.6" strokeLinejoin="round" />
            <path d={`M${P.ax} ${P.ay}L${P.ax + 20} ${P.by}H${P.rx}Z`} fill="#0b1124" opacity=".55" />
            <path d={`M${P.ax} ${P.ay}L${P.ax + 20} ${P.by}`} stroke="#f6f0de" strokeOpacity=".22" strokeWidth="1.2" />
          </svg>
          <svg width={lw} height={H} viewBox={`0 0 ${lw} ${H}`} className={s.svg} aria-hidden="true">
            <path d={`M0 ${ENTRY[1] + 46}L${ENTRY[0]} ${ENTRY[1]}`} stroke="#fff6d2" strokeWidth="3" strokeLinecap="round" strokeDasharray="0.1 16" className={s.travel} />
            {run && <circle cx={X0 + ((TOTAL - KINDS[run.k].stale - KINDS[run.k].missing + done[run.k]) / TOTAL) * len} cy={ROWS[run.k]} r="5" fill="#fff8e2" className={s.spark} />}
          </svg>
          {/* words on the measures */}
          {!compact && KINDS.map((k, i) => {
            const need = k.stale + k.missing, left = need - done[i];
            return (
              <div key={k.id} className={s.label} style={{ top: ROWS[i] - 44, left: X0, '--ray': k.ray }}>
                <b><Icon name={k.icon} size={15} />{t(`index.kinds.${k.id}`)}</b>
                <span className={s.models}>{t(`index.models.${k.id}`)}</span>
                <State k={k} i={i} left={left} done={done} t={t} />
              </div>
            );
          })}
          </div>
        </div>
        {compact && (
          <ul className={s.legend}>
            {KINDS.map((k, i) => (
              <li key={k.id} style={{ '--ray': k.ray }}>
                <b><Icon name={k.icon} size={15} />{t(`index.kinds.${k.id}`)}</b>
                <State k={k} i={i} left={k.stale + k.missing - done[i]} done={done} t={t} />
              </li>
            ))}
          </ul>
        )}

        <div className={s.foot}>
          <div className={s.action}>
            {finished
              ? <Button variant="secondary" icon="refresh" onClick={() => { setDone([0, 0, 0]); setRun(null); }}>{t('index.again')}</Button>
              : <Button variant="primary" size="lg" icon="reindex" onClick={() => !run && setRun({ k: 0, at: performance.now() })} className={run ? s.busy : undefined}>
                  {run ? t('index.running', { kind: t(`index.kinds.${KINDS[run.k].id}`), k: done[run.k], n: KINDS[run.k].stale + KINDS[run.k].missing }) : t('index.run', { n: WAITING })}
                </Button>}
            <span className={cx(s.waiting, 'num')}>{finished ? t('index.upToDate') : t('index.waiting', { n: waiting })}</span>
          </div>
          <p className={s.rule}>
            <Icon name="bell" size={16} />
            <span>{t('index.auto', { n: '\u0000' }).split('\u0000').flatMap((part, i) => (i ? [
              <span key="n" className={s.stepper}>
                <button type="button" onClick={() => setRule((v) => Math.max(1, v - 1))} aria-label="−"><Icon name="minus" size={12} /></button>
                <b className="num">{rule}</b>
                <button type="button" onClick={() => setRule((v) => Math.min(999, v + 1))} aria-label="+"><Icon name="plus" size={12} /></button>
              </span>, part] : [part]))}</span>
          </p>
        </div>
      </Wrap>
    </Section>
  );
}

/** A measure's state in words: what is outdated and what is not indexed yet — or up to date. */
function State({ k, i, left, done, t }) {
  const stale = k.stale - Math.min(k.stale, done[i]);
  return (
    <span className={cx(s.state, 'num')}>
      {left > 0
        ? <>{stale > 0 && <em className={s.stale}>{t('index.states.stale')} {stale}</em>}<em>{t('index.states.missing')} {Math.max(0, left - Math.max(0, k.stale - done[i]))}</em></>
        : <em className={s.ok}><Icon name="check" size={13} />{t('index.states.done')}</em>}
    </span>
  );
}
