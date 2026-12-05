// AI assistants through MCP: one errand, run against the key's permissions. Change the preset — or tick the boxes
// yourself — and the conversation plays again: what the key does not allow is refused, and the assistant says so.
import { useEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Segmented } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { LogoMark } from '../icons/Logo.jsx';
import { GROUP, coverOf, filesOf, srcOf } from '../gallery/library.js';
import { cx, useInView, useReducedMotion } from '../lib/hooks.js';
import s from './Assistants.module.css';

const PERMS = { group: ['query', 'edit', 'delete'], colorGroup: ['query', 'create', 'edit', 'delete'], file: ['query', 'create', 'edit', 'delete'] };
const PRESETS = {
  read: { group: ['query'], colorGroup: ['query'], file: ['query'] },
  organize: { group: ['query', 'edit'], colorGroup: ['query', 'create', 'edit'], file: ['query', 'edit'] },
  full: PERMS,
};
const keyOf = (c, p) => `${c}.${p}`;
const setOf = (preset) => new Set(Object.entries(PRESETS[preset]).flatMap(([c, ps]) => ps.map((p) => keyOf(c, p))));

export function Assistants() {
  const { t } = useT();
  const [perms, setPerms] = useState(() => setOf('organize'));
  const [run, setRun] = useState(0);
  const [step, setStep] = useState(0);
  const box = useRef(null);
  const chat = useRef(null);
  // the conversation plays when the conversation itself is on screen (on a phone the key's card comes after it)
  const seen = useInView(chat, { threshold: 0.45, once: true });
  const reduce = useReducedMotion();
  const preset = Object.keys(PRESETS).find((p) => { const x = setOf(p); return x.size === perms.size && [...x].every((k) => perms.has(k)); }) ?? null;
  const retouch = useMemo(() => filesOf('chara').filter((f) => f.user.includes(2)), []);

  // what happens, given the key: look up the files, then make the colour group with them
  const canFind = perms.has('file.query');
  const canMake = perms.has('colorGroup.create') && perms.has('file.edit');
  const steps = [
    { kind: 'you' },
    { kind: 'tool', name: 'search', ok: canFind, text: canFind ? t('assistants.found', { n: retouch.length }) : null },
    ...(canFind ? [{ kind: 'tool', name: 'create_color_group', ok: canMake, text: canMake ? t('assistants.created', { n: retouch.length }) : t('assistants.denied') }] : []),
    { kind: 'reply', ok: canFind && canMake },
  ];

  // the conversation plays in, a step at a time, whenever the key changes
  useEffect(() => {
    if (!seen) return undefined;
    setStep(0);
    const timers = steps.map((_, i) => setTimeout(() => setStep(i + 1), reduce ? 0 : 250 + i * 650));
    return () => timers.forEach(clearTimeout);
  }, [seen, run, canFind, canMake]);   // eslint-disable-line react-hooks/exhaustive-deps

  const flip = (k) => setPerms((old) => { const n = new Set(old); if (n.has(k)) n.delete(k); else n.add(k); return n; });

  return (
    <Section id="assistants" tone="day" className={s.section}>
      <Wrap>
        <Head k="assistants" />
        <div ref={box} className={s.layout}>
          <div ref={chat} className={s.chat}>
            <header className={s.chatHead}>
              <span className={s.mcp}><Icon name="mcp" size={16} />MCP</span>
              <span className={s.endpoint}>http://127.0.0.1:6170/mcp</span>
              <button type="button" className={s.replay} onClick={() => setRun((r) => r + 1)}><Icon name="refresh" size={14} />{t('assistants.replay')}</button>
            </header>
            <ol className={s.lines}>
              {steps.slice(0, step).map((st, i) => {
                if (st.kind === 'you') return <li key={`y${run}`} className={s.you}><span className={s.who}>{t('assistants.you')}</span><p>{t('assistants.ask')}</p></li>;
                if (st.kind === 'tool') return (
                  <li key={`${st.name}${run}${st.ok}`} className={s.tool} data-ok={st.ok}>
                    <span className={s.call}><Icon name={st.ok ? 'check-circle' : 'x-circle'} size={15} /><code>{st.name}</code></span>
                    <span className={s.result}>{st.ok ? st.text : (st.text ?? t('assistants.denied'))}</span>
                    {st.ok && st.name === 'search' && <span className={s.thumbs}>{retouch.map((f) => <img key={f.id} src={srcOf(f)} alt="" />)}</span>}
                  </li>
                );
                return (
                  <li key={`r${run}${st.ok}`} className={s.reply}>
                    <span className={s.who}><LogoMark size={14} />{t('assistants.assistant')}</span>
                    <p>{st.ok ? t('assistants.doneReply', { n: retouch.length }) : t('assistants.deniedReply', { n: retouch.length })}</p>
                  </li>
                );
              })}
              {step < steps.length && seen && <li className={s.typing} aria-hidden="true"><i /><i /><i /></li>}
            </ol>
          </div>

          <aside className={s.key}>
            <header className={s.keyHead}>
              <span className={s.keyIcon}><Icon name="key" size={18} /></span>
              <div>
                <b>{t('assistants.key')}</b>
                <small>•••• 7c2f · {t('assistants.lastUsed')}</small>
              </div>
            </header>
            <div className={s.scope}>
              <span className={s.fan}>{['chara', 'starry'].map((k, i) => <img key={k} src={coverOf(GROUP[k])} alt="" style={{ '--k': i }} />)}<i><Icon name="plus" size={12} /></i></span>
              <span>{t('assistants.scope')}</span>
            </div>
            <Segmented size="sm" value={preset ?? ''} onChange={(p) => setPerms(setOf(p))} label={t('assistants.kicker')}
              options={Object.keys(PRESETS).map((p) => ({ value: p, label: t(`assistants.presets.${p}`) }))} className={s.presets} />
            <div className={s.matrix}>
              {Object.entries(PERMS).map(([c, ps]) => (
                <div key={c} className={s.mRow}>
                  <span className={s.mHead}><Icon name={{ group: 'gallery', colorGroup: 'swatches', file: 'image' }[c]} size={15} />{t(`assistants.groups.${c}`)}</span>
                  <span className={s.mCells}>
                    {ps.map((p) => {
                      const on = perms.has(keyOf(c, p));
                      return (
                        <button key={p} type="button" role="checkbox" aria-checked={on} className={cx(s.perm, p === 'delete' && s.danger)} data-on={on || undefined} onClick={() => flip(keyOf(c, p))}>
                          <i><svg viewBox="0 0 12 12"><path d="m2.6 6.3 2.2 2.2 4.6-4.9" /></svg></i>{t(`assistants.perms.${c}.${p}`)}
                        </button>
                      );
                    })}
                  </span>
                </div>
              ))}
            </div>
          </aside>
        </div>
      </Wrap>
    </Section>
  );
}
