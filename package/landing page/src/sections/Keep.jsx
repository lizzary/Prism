// Keeping things: snapshots on a timeline (make one, and the changes waiting below "Now" go into it), the undo a
// delete leaves behind — and statistics: where the space goes, split like light, and a year of days as stars.
import { useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Button } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { GROUP, coverOf, filesOf, srcOf } from '../gallery/library.js';
import { seeded } from '../gallery/random.js';
import { cx } from '../lib/hooks.js';
import s from './Keep.module.css';

const SNAP_X = [0.06, 0.27, 0.48, 0.68];
const CHANGED = ['chara', 'starry', 'colors'];

export function Keep() {
  return (
    <Section id="keep" chapter="keep" tone="night" className={s.section}>
      <Wrap>
        <Head k="keep" />
        <Timeline />
        <Head k="stats" kicker={false} className={s.statsHead} />
        <Stats />
      </Wrap>
    </Section>
  );
}

function Timeline() {
  const { t } = useT();
  const [made, setMade] = useState(false);
  const [saving, setSaving] = useState(false);
  const [hover, setHover] = useState(null);
  const [undone, setUndone] = useState(false);
  const snaps = t('keep.snaps');
  const dates = t('keep.dates');
  const all = made ? [...snaps, t('keep.newSnap')] : snaps;
  const create = () => {
    setSaving(true);
    setTimeout(() => { setSaving(false); setMade(true); }, 1100);
  };
  return (
    <div className={s.timeline}>
      <div className={s.line}>
        <span className={s.track} />
        {all.map((name, i) => {
          const x = i < SNAP_X.length ? SNAP_X[i] : 0.84;
          const fresh = i === SNAP_X.length;
          return (
            <div key={name} className={s.snap} data-fresh={fresh || undefined} data-head={i === all.length - 1 || undefined} style={{ left: `${x * 100}%` }}
              onPointerEnter={() => setHover(i)} onPointerLeave={() => setHover(null)}>
              <span className={s.name}>{name}</span>
              <i className={s.diamond} />
              <span className={s.date}>{fresh ? dates[4] : dates[i]}</span>
              {hover === i && (
                <div className={s.peek}>
                  <span className={s.peekCovers}>{['starry', 'chara', 'land'].map((k) => <img key={k} src={coverOf(GROUP[k])} alt="" />)}</span>
                  <span className="num">{t('keep.files', { n: [612, 1104, 1690, 1804, 1931][i].toLocaleString() })}</span>
                  <Button size="sm" variant="secondary" icon="history">{t('keep.load')}</Button>
                </div>
              )}
            </div>
          );
        })}
        <div className={s.now}><i />{t('keep.now')}</div>
      </div>

      <div className={s.below}>
        <div className={s.changes} data-clean={made || undefined}>
          <header>
            <b>{t('keep.unsaved')}</b>
            {!made && <span className="num">{t('keep.changed', { n: CHANGED.length })}</span>}
          </header>
          {made ? <p className={s.clean}><Icon name="check-circle" size={16} />{t('keep.clean')}<button type="button" onClick={() => setMade(false)}>{t('keep.again')}</button></p> : (
            <ul>
              {t('keep.changes').map((c, i) => (
                <li key={c.group}>
                  <img src={coverOf(GROUP[CHANGED[i]])} alt="" />
                  <span><b>{c.group}</b><small>{c.what}</small></span>
                </li>
              ))}
            </ul>
          )}
          {!made && <Button variant="primary" icon="snapshot" onClick={create} className={s.create}>{saving ? t('keep.creating') : t('keep.create')}</Button>}
        </div>
        <div className={s.toast} data-undone={undone || undefined}>
          <span className={s.ring}><svg viewBox="0 0 36 36" className={s.ringSvg}><circle cx="18" cy="18" r="15.5" /><circle cx="18" cy="18" r="15.5" className={s.ringLeft} /></svg><Icon name={undone ? 'check' : 'trash'} size={15} /></span>
          <span className={s.toastText}>
            <b>{undone ? t('keep.restored', { n: 3 }) : t('keep.deleted', { n: 3 })}</b>
            <small>{undone ? <span className={s.thumbs}>{filesOf('cats').slice(0, 3).map((f) => <img key={f.id} src={srcOf(f)} alt="" />)}</span> : t('keep.left', { n: 10 })}</small>
          </span>
          {!undone && <button type="button" onClick={() => setUndone(true)}><Icon name="undo" size={14} />{t('keep.undo')}</button>}
          {undone && <button type="button" onClick={() => setUndone(false)} className={s.quiet}>{t('keep.again')}</button>}
        </div>
      </div>
    </div>
  );
}

// ------------------------------------------------------------------ statistics
const PARTS = [
  { id: 'files', bytes: 8.2e9, color: '#e9c460' },
  { id: 'previews', bytes: 0.64e9, color: '#dc8f84' },
  { id: 'database', bytes: 0.052e9, color: '#b49ad8' },
  { id: 'embedding', bytes: 0.096e9, color: '#86a5da' },
  { id: 'snapshots', bytes: 1.4e9, color: '#7fb8a8' },
];
const gb = (b) => (b >= 1e9 ? `${(b / 1e9).toFixed(1)} GB` : `${Math.round(b / 1e6)} MB`);

function Stats() {
  const { t, lang } = useT();
  const [hot, setHot] = useState(null);
  const total = PARTS.reduce((a, p) => a + p.bytes, 0);
  return (
    <div className={s.stats}>
      <div className={s.spectrum} onPointerLeave={() => setHot(null)}>
        <svg viewBox="0 0 220 140" className={s.prism} aria-hidden="true">
          <path d="M0 108 92 76" stroke="#f6f0de" strokeWidth="2" strokeLinecap="round" opacity=".85" />
          <path d="M0 108 92 76" stroke="#fff6d2" strokeWidth="3" strokeLinecap="round" strokeDasharray="0.1 12" className={s.travel} />
          {PARTS.map((p, i) => <path key={p.id} d={`M128 ${72 + i * 3}C170 ${64 + i * 6} 190 ${30 + i * 22} 220 ${24 + i * 23}`} stroke={p.color} strokeWidth={hot === i ? 3.2 : 2} fill="none" opacity={hot == null || hot === i ? 1 : 0.3} />)}
          <path d="M110 24 146 112H74Z" fill="#16203f" stroke="#f6f0de" strokeWidth="2" strokeLinejoin="round" />
          <path d="M110 24 118 112h28Z" fill="#0b1124" opacity=".55" />
        </svg>
        <div className={s.bars}>
          <p className={s.total}><span>{t('stats.total')}</span><b className="num">{gb(total)}</b></p>
          <div className={s.bar}>
            {PARTS.map((p, i) => <span key={p.id} style={{ flex: p.bytes, background: p.color, opacity: hot == null || hot === i ? 1 : 0.3 }} onPointerEnter={() => setHot(i)} />)}
          </div>
          <ul className={s.legend}>
            {PARTS.map((p, i) => (
              <li key={p.id} data-hot={hot === i || undefined} onPointerEnter={() => setHot(i)}>
                <i style={{ background: p.color }} />{t(`stats.parts.${p.id}`)}<b className="num">{gb(p.bytes)}</b><span className="num">{((p.bytes / total) * 100).toFixed(p.bytes / total < 0.01 ? 1 : 0)}%</span>
              </li>
            ))}
          </ul>
        </div>
      </div>
      <StarYear lang={lang} t={t} />
    </div>
  );
}

/** A year of days, one star each: the brighter and larger, the longer Prism was open and the more came in. */
function StarYear({ lang, t }) {
  const days = useMemo(() => {
    const r = seeded('landing|year');
    const out = [];
    const end = Date.UTC(2026, 11, 5);
    for (let i = 0; i < 53 * 7; i++) {
      const d = new Date(end - (53 * 7 - 1 - i) * 86400e3);
      const weekend = d.getUTCDay() === 0 || d.getUTCDay() === 6;
      const used = r.chance(weekend ? 0.82 : 0.55) ? Math.round(r.range(4, weekend ? 150 : 70)) : 0;
      const added = used && r.chance(0.18) ? r.int(8, 96) : 0;
      out.push({ d, used, added, v: Math.min(1, used / 120 + added / 160) });
    }
    return out;
  }, []);
  const [at, setAt] = useState(null);
  const fmt = new Intl.DateTimeFormat(lang, { weekday: 'short', month: 'short', day: 'numeric' });
  const usedDays = days.filter((x) => x.used).length;
  const hours = Math.round(days.reduce((a, x) => a + x.used, 0) / 60);
  let run = 0, best = 0;
  for (const x of days) { run = x.used ? run + 1 : 0; best = Math.max(best, run); }
  const cur = at != null ? days[at] : null;
  const ref = useRef(null);
  return (
    <div className={s.year}>
      <header className={s.yearHead}>
        <b>{t('stats.year')}</b>
        <span className="num">{t('stats.days', { n: usedDays })} · {t('stats.hours', { n: hours })} · {t('stats.streak', { n: best })}</span>
      </header>
      {/* the stars, painted once; the brightest twinkle in a layer of their own above, so a twinkle repaints only it */}
      <div className={s.skyBox}>
        <svg ref={ref} viewBox={`0 0 ${53 * 14} ${7 * 14}`} className={s.sky} onPointerLeave={() => setAt(null)}>
          {days.map((x, i) => {
            const col = Math.floor(i / 7), row = i % 7, cx0 = col * 14 + 7, cy0 = row * 14 + 7;
            const r0 = x.used ? 1.4 + x.v * 3.4 : 1;
            return (
              <g key={i} onPointerEnter={() => setAt(i)} className={cx(s.day, at === i && s.dayOn)}>
                <rect x={cx0 - 7} y={cy0 - 7} width="14" height="14" fill="transparent" />
                {x.v > 0.72 && <path d={`M${cx0 - 6} ${cy0}H${cx0 + 6}M${cx0} ${cy0 - 6}V${cy0 + 6}`} stroke="#f1d27a" strokeWidth=".6" opacity=".7" />}
                <circle cx={cx0} cy={cy0} r={r0} fill={x.used ? '#f1d27a' : '#4c515b'} opacity={x.used ? 0.35 + x.v * 0.65 : 0.5} />
              </g>
            );
          })}
        </svg>
        <svg viewBox={`0 0 ${53 * 14} ${7 * 14}`} className={s.glints} aria-hidden="true">
          {days.map((x, i) => x.v > 0.6 && (
            <circle key={i} cx={Math.floor(i / 7) * 14 + 7} cy={(i % 7) * 14 + 7} r={2.2 + x.v * 3} fill="#fff6d6" style={{ '--tw': `${(i * 0.37) % 4}s` }} className={s.twinkle} />
          ))}
        </svg>
      </div>
      <p className={s.dayLine} aria-live="polite">
        {cur ? t('stats.day', { date: fmt.format(cur.d), min: cur.used, n: cur.added }) : <span className={s.scale}>{t('stats.less')}<i /><i /><i /><i />{t('stats.more')}</span>}
      </p>
    </div>
  );
}
