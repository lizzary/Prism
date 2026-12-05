// Search: the app's search box over the sample gallery — tags, prompts, groups, a description in your own words, or
// a picture to start from, all at once. While nobody has touched it, it types a few searches by itself.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Icon } from '../icons/Icon.jsx';
import { GROUPS, coverOf, srcOf } from '../gallery/library.js';
import { search } from '../gallery/search.js';
import { cx, useInView, useReducedMotion } from '../lib/hooks.js';
import s from './Find.module.css';

const DOMAINS = [['tags', 'tags'], ['positive', 'prompt-plus'], ['negative', 'prompt-minus'], ['semantic', 'text-image'], ['similar', 'image-search']];
const SHOWN = 21;

export function Find() {
  const { t } = useT();
  const [q, setQ] = useState('');
  const [domains, setDomains] = useState(() => new Set(['tags', 'positive', 'negative', 'semantic']));
  const [ref, setRef] = useState(null);
  const [active, setActive] = useState(0);
  const [demo, setDemo] = useState(true);
  const box = useRef(null);
  const input = useRef(null);
  const seen = useInView(box, { threshold: 0.4 });
  const reduce = useReducedMotion();

  const names = useMemo(() => Object.fromEntries(GROUPS.map((g) => [g.key, t(`data.groups.${g.key}`)])), [t]);
  const res = useMemo(() => search(q, domains, { ref, names, userTags: t('data.userTags') }), [q, domains, ref, names, t]);
  const files = res.files.slice(0, SHOWN);
  const cur = files[Math.min(active, files.length - 1)];
  useEffect(() => { setActive(0); }, [q, domains, ref]);

  // the search types itself while it is on screen and untouched
  const examples = t('find.examples');
  useEffect(() => {
    if (!demo || !seen) return undefined;
    const all = ['tags', 'positive', 'negative', 'semantic'];
    const script = [[examples[0], all], [examples[1], all], [examples[2], all], [examples[4], ['negative']]];
    let alive = true;
    const timers = [];
    const later = (ms) => new Promise((r) => timers.push(setTimeout(r, ms)));
    (async () => {
      for (let round = 0; alive; round++) {
        const [text, ds] = script[round % script.length];
        setDomains(new Set(ds));
        setRef(null);
        for (let i = 0; i <= text.length && alive; i++) { setQ(text.slice(0, i)); await later(reduce ? 0 : 70); }
        await later(3400);
        if (!alive) break;
        for (let i = 3; i < Math.min(9, SHOWN) && alive; i += 2) { setActive(i); await later(700); }
        await later(1200);
      }
    })();
    return () => { alive = false; timers.forEach(clearTimeout); };
  }, [demo, seen, reduce, examples.join('|')]);   // eslint-disable-line react-hooks/exhaustive-deps
  const take = () => setDemo(false);

  const toggle = (d) => {
    take();
    setDomains((old) => { const n = new Set(old); if (n.has(d)) n.delete(d); else n.add(d); return n; });
  };
  const like = (f) => { take(); setRef(f); setQ(''); setDomains(new Set(['similar'])); input.current?.focus(); };

  return (
    <Section id="find" chapter="find" tone="night" className={s.section}>
      <Wrap>
        <Head k="find" />
        <div ref={box} className={cx(s.palette, 'day')} onPointerDown={take}>
          <div className={s.inputRow}>
            <Icon name="search" size={20} className={s.lens} />
            {ref && (
              <span className={s.refChip}>
                <img src={srcOf(ref)} alt="" />{t('find.similarTo')}
                <button type="button" aria-label={t('find.clearImage')} onClick={() => { setRef(null); setDomains(new Set(['tags', 'positive', 'negative', 'semantic'])); }}><Icon name="close" size={12} /></button>
              </span>
            )}
            <input ref={input} value={q} placeholder={t('find.placeholder')} aria-label={t('find.placeholder')}
              onChange={(e) => { take(); setQ(e.target.value); }} onFocus={take}
              onKeyDown={(e) => {
                if (e.key === 'ArrowRight' || e.key === 'ArrowDown') { setActive((a) => Math.min(files.length - 1, a + (e.key === 'ArrowDown' ? 7 : 1))); }
                if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') { setActive((a) => Math.max(0, a - (e.key === 'ArrowUp' ? 7 : 1))); }
                if (e.key === 'Escape') { setQ(''); setRef(null); }
              }} />
            {demo && seen && <i className={s.caret} aria-hidden="true" />}
            <kbd>Esc</kbd>
          </div>
          <div className={s.domains} role="group" aria-label={t('find.kicker')}>
            {DOMAINS.map(([d, icon], i) => (
              <button key={d} type="button" className={s.domain} data-on={domains.has(d) || undefined} data-gap={i === 3 || undefined}
                onClick={() => toggle(d)} aria-pressed={domains.has(d)}>
                <Icon name={icon} size={15} />{t(`find.domains.${d}`)}
              </button>
            ))}
          </div>

          <div className={s.results}>
            {!q && !ref ? <p className={s.idle}>{t('find.idle')}</p> : (
              <>
                {res.groups.length > 0 && (
                  <section className={s.groups}>
                    <h4>{t('find.groups')}</h4>
                    <ul>{res.groups.map((k) => { const g = GROUPS.find((x) => x.key === k); return <li key={k}><img src={coverOf(g)} alt="" /><b>{names[k]}</b><span>{t('app.files', { n: g.count })}</span></li>; })}</ul>
                  </section>
                )}
                <section>
                  <h4>{t('find.files')}<span className="num">{t('find.results', { n: res.files.length })}</span></h4>
                  {files.length ? (
                    <ul className={s.grid}>
                      {files.map((r, i) => (
                        <li key={r.f.id} data-on={i === active || undefined} onPointerEnter={() => setActive(i)} style={{ '--i': i }}>
                          <img src={srcOf(r.f)} alt="" loading="lazy" decoding="async" />
                          <span className={s.badges}>{[...new Set(r.why.map((w) => w.domain))].map((d) => <Icon key={d} name={DOMAINS.find((x) => x[0] === d)[1]} size={12} />)}</span>
                          <button type="button" className={s.like} onClick={() => like(r.f)} aria-label={t('find.findSimilar')} title={t('find.findSimilar')}><Icon name="image-search" size={14} /></button>
                        </li>
                      ))}
                    </ul>
                  ) : <p className={s.idle}>{t('find.none', { q })}</p>}
                </section>
              </>
            )}
          </div>

          <footer className={s.why} aria-live="polite">
            {cur ? (
              <>
                <img src={srcOf(cur.f)} alt="" />
                <span className={s.whyName}>{names[cur.f.group]}</span>
                <span className={s.reasons}>{cur.why.slice(0, 3).map((w, i) => <Reason key={i} w={w} t={t} />)}</span>
                <button type="button" className={s.likeWide} onClick={() => like(cur.f)}><Icon name="image-search" size={14} />{t('find.findSimilar')}</button>
              </>
            ) : <span className={s.whyEmpty}><Icon name="search" size={14} />{t('find.placeholder')}</span>}
          </footer>
        </div>
        <p className={s.try}>
          <span>{t('find.try')}</span>
          {examples.map((x, i) => (
            <button key={x} type="button" onClick={() => { take(); setRef(null); setQ(x); setDomains(new Set(i === 4 ? ['negative'] : ['tags', 'positive', 'negative', 'semantic'])); }}>{x}</button>
          ))}
        </p>
      </Wrap>
    </Section>
  );
}

/** Why a result matched: the field, and the words that matched, marked. */
function Reason({ w, t }) {
  const label = <b>{t(`find.matched.${w.domain}`)}</b>;
  if (w.domain === 'semantic' || w.domain === 'similar') return <span className={s.reason}>{label}<em className="num">{t('find.alike', { n: Math.round(50 + w.sim * 46) })}</em></span>;
  if (w.domain === 'tags') {
    const i = w.text.toLowerCase().indexOf(w.term.toLowerCase());
    return <span className={s.reason}>{label}{i < 0 ? w.text : <>{w.text.slice(0, i)}<mark>{w.text.slice(i, i + w.term.length)}</mark>{w.text.slice(i + w.term.length)}</>}</span>;
  }
  const a = Math.max(0, w.at - 24), b = Math.min(w.text.length, w.at + w.term.length + 28);
  return (
    <span className={s.reason}>{label}
      <span className={s.snippet}>{a > 0 && '…'}{w.text.slice(a, w.at)}<mark>{w.text.slice(w.at, w.at + w.term.length)}</mark>{w.text.slice(w.at + w.term.length, b)}{b < w.text.length && '…'}</span>
    </span>
  );
}
