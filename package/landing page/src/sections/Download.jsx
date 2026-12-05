// The end of the page: the mark once more, its light spread wide — and the way to get Prism.
import { useT } from '../i18n/index.jsx';
import { Section, Wrap } from '../components/Section.jsx';
import { Reveal } from '../components/Reveal.jsx';
import { Button } from '../components/controls.jsx';
import { Icon } from '../icons/Icon.jsx';
import { SITE } from '../site.js';
import { cx } from '../lib/hooks.js';
import { GitHubMark } from '../components/GitHubMark.jsx';
import s from './Download.module.css';

const RAYS = [['#e9c460', -13], ['#dc8f84', 0], ['#86a5da', 13]];

export function Download() {
  const { t, zh } = useT();
  return (
    <Section id="download" chapter="download" tone="night" className={s.section}>
      <Reveal className={s.light} aria-hidden="true" margin="0px 0px -20% 0px">
        {/* the glow and the travelling light are layers of their own: the drawing is painted once */}
        <div className={s.glow} />
        <svg viewBox="0 0 1600 420" preserveAspectRatio="xMidYMid slice">
          <defs>
            <linearGradient id="dl-beam" x1="0" x2="700" y1="0" y2="0" gradientUnits="userSpaceOnUse">
              <stop offset="0" stopColor="#f6f0de" stopOpacity="0" /><stop offset="1" stopColor="#f6f0de" stopOpacity=".9" />
            </linearGradient>
            {RAYS.map(([c], i) => (
              <linearGradient key={i} id={`dl-ray${i}`} x1="860" x2="1600" y1="0" y2="0" gradientUnits="userSpaceOnUse">
                <stop offset="0" stopColor={c} stopOpacity=".95" /><stop offset="1" stopColor={c} stopOpacity="0" />
              </linearGradient>
            ))}
          </defs>
          <path d="M0 330 760 244" stroke="url(#dl-beam)" strokeWidth="2.4" strokeLinecap="round" />
          {RAYS.map(([, d], i) => (
            <path key={i} d={`M${838 + i * 4} ${226 + i * 9}C1000 ${214 + i * 10 + d * 2} 1200 ${200 + d * 9} 1600 ${170 + i * 70 + d * 4}`} stroke={`url(#dl-ray${i})`} strokeWidth="3.2" fill="none" strokeLinecap="round" className={s.ray} style={{ '--d': `${i * 0.25}s` }} />
          ))}
          <path d="M800 120 872 300H728Z" fill="#16203f" stroke="#f6f0de" strokeWidth="2.6" strokeLinejoin="round" />
          <path d="M800 120 816 300h56Z" fill="#0b1124" opacity=".55" />
        </svg>
        <svg viewBox="0 0 1600 420" preserveAspectRatio="xMidYMid slice">
          <path d="M0 330 760 244" stroke="#fff6d2" strokeWidth="3" strokeLinecap="round" strokeDasharray="0.1 18" className={s.travel} />
        </svg>
      </Reveal>
      <Wrap>
        <Reveal className={s.head}>
          <h2 className={cx(s.title, 'r', zh && 'kai')}>{t('download.title')}</h2>
          <p className={cx(s.body, 'r')} style={{ '--i': 1 }}>{t('download.body')}</p>
        </Reveal>
        <Reveal className={s.packages}>
          {['cpu', 'cuda'].map((k, i) => (
            <div key={k} className={cx(s.pkg, 'r')} style={{ '--i': i + 2 }}>
              <span className={s.pkgIcon}><Icon name={k === 'cpu' ? 'chip' : 'gpu'} size={22} /></span>
              <h3>{t(`download.packages.${k}.name`)}</h3>
              <p>{t(`download.packages.${k}.body`)}</p>
              <div className={s.get}>
                <Button as="a" href={SITE.downloads[k]} variant={k === 'cpu' ? 'primary' : 'secondary'} size="lg" icon="download" download>{t('download.get')}</Button>
                <span className={cx(s.file, 'num')}>{SITE.downloads[k].split('/').pop()}</span>
              </div>
            </div>
          ))}
        </Reveal>
        <Reveal as="ol" className={s.steps}>
          {t('download.steps').map((step, i) => (
            <li key={i} className="r" style={{ '--i': i + 4 }}><b className="num">{i + 1}</b>{step}</li>
          ))}
        </Reveal>
        <p className={s.version}>
          {t('download.version', { version: SITE.version })} · Windows x64 ·{' '}
          <a href={SITE.repo} target="_blank" rel="noopener noreferrer"><GitHubMark size={14} />{t('footer.source')}</a>
        </p>
      </Wrap>
    </Section>
  );
}
