// Server mode: the gallery on the phone in your hand. The switches are live: with server mode off the phone can't
// reach Prism; with a password, it asks for it first (and types it in by itself).
import { useEffect, useMemo, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Switch } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { LogoMark } from '../icons/Logo.jsx';
import { GROUPS, coverOf } from '../gallery/library.js';
import { encodeQr } from '../lib/qr.js';
import { useInView } from '../lib/hooks.js';
import still from '../assets/starry-still.webp';
import s from './Anywhere.module.css';

const ADDRESS = 'http://192.168.1.20:6170';

function Qr({ text }) {
  const q = useMemo(() => encodeQr(text), [text]);
  if (!q) return null;
  const cells = [];
  for (let y = 0; y < q.size; y++) for (let x = 0; x < q.size; x++) if (q.dark(x, y)) cells.push(`M${x} ${y}h1v1h-1z`);
  return (
    <svg viewBox={`-2 -2 ${q.size + 4} ${q.size + 4}`} className={s.qr} aria-hidden="true" shapeRendering="crispEdges">
      <rect x="-2" y="-2" width={q.size + 4} height={q.size + 4} fill="#faf7f1" />
      <path d={cells.join('')} fill="#232a37" />
    </svg>
  );
}

export function Anywhere() {
  const { t } = useT();
  const [server, setServer] = useState(true);
  const [password, setPassword] = useState(true);
  const [typed, setTyped] = useState(0);
  const phone = useRef(null);
  const seen = useInView(phone, { threshold: 0.4 });
  const locked = server && password && typed < 5;

  // the password goes in by itself, a dot at a time, whenever the phone has to ask
  useEffect(() => {
    if (!seen || !server || !password || typed >= 5) return undefined;
    const id = setTimeout(() => setTyped((n) => n + 1), typed === 0 ? 1100 : typed === 4 ? 700 : 260);
    return () => clearTimeout(id);
  }, [seen, server, password, typed]);
  const flipServer = (v) => { setServer(v); setTyped(0); };
  const flipPassword = (v) => { setPassword(v); setTyped(0); };

  return (
    <Section id="anywhere" chapter="keep" tone="day" className={s.section}>
      <Wrap className={s.layout}>
        <div className={s.left}>
          <Head k="anywhere" />
          <div className={s.card}>
            <label className={s.row}>
              <Icon name="broadcast" size={18} /><span>{t('anywhere.server')}</span>
              <em>{server ? t('anywhere.on') : t('anywhere.off')}</em><Switch on={server} onChange={flipServer} label={t('anywhere.server')} />
            </label>
            <label className={s.row}>
              <Icon name="lock" size={18} /><span>{t('anywhere.password')}</span>
              <em>{password ? t('anywhere.on') : t('anywhere.off')}</em><Switch on={password} onChange={flipPassword} label={t('anywhere.password')} />
            </label>
            <div className={s.address} data-off={!server || undefined}>
              <Qr text={ADDRESS} />
              <div>
                <small>{t('anywhere.address')}</small>
                <b className="num">{ADDRESS}</b>
                <span><Icon name="phone" size={14} />{t('anywhere.scan')}</span>
              </div>
            </div>
          </div>
        </div>

        <div ref={phone} className={s.phone} aria-hidden="true">
          <div className={s.screen} data-state={!server ? 'off' : locked ? 'locked' : 'home'}>
            <div className={s.home}>
              <div className={s.band} style={{ backgroundImage: `url(${still})` }}>
                <div className={s.mBar}><LogoMark size={18} /><b>Prism</b><Icon name="search" size={16} /><Icon name="more" size={16} /></div>
                <p className={s.hello}>{t('app.greeting.evening')}</p>
                <p className={s.prompt}>{t('app.prompt')}</p>
              </div>
              <div className={s.mGroups}>
                <p className={s.mTitle}>{t('app.groups')}<span>{GROUPS.length}</span></p>
                <div className={s.mWall}>
                  {GROUPS.slice(0, 10).map((g) => (
                    <figure key={g.key}><img src={coverOf(g)} alt="" /><figcaption>{t(`data.groups.${g.key}`)}</figcaption></figure>
                  ))}
                </div>
              </div>
            </div>
            <div className={s.login}>
              <LogoMark size={34} />
              <p>{t('anywhere.login')}</p>
              <span className={s.dots}>{[0, 1, 2, 3, 4].map((i) => <i key={i} data-on={i < typed || undefined} />)}</span>
              <span className={s.enter}>{t('anywhere.enter')}</span>
            </div>
            <div className={s.off}>
              <Icon name="wifi" size={30} />
              <p>{t('anywhere.offline')}</p>
            </div>
          </div>
        </div>
      </Wrap>
    </Section>
  );
}
