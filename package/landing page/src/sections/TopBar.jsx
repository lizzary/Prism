// The page's bar: clear over the painting, smoked glass once the page moves, paper over the paper sections.
// The section on screen is marked in the links by a small star.
import { useEffect, useState } from 'react';
import { useT, LANGS, loadChineseFonts } from '../i18n/index.jsx';
import { Logo } from '../icons/Logo.jsx';
import { Segmented, Button } from '../components/controls.jsx';
import { cx } from '../lib/hooks.js';
import { GitHubMark } from '../components/GitHubMark.jsx';
import { SITE } from '../site.js';
import s from './TopBar.module.css';

const LINKS = [['organize', 'organize'], ['look', 'look'], ['find', 'find'], ['assistants', 'assistants'], ['inside', 'inside']];

export function TopBar() {
  const { t, lang, setLang } = useT();
  const [tone, setTone] = useState('night');
  const [solid, setSolid] = useState(false);
  const [here, setHere] = useState(null);

  useEffect(() => {
    let raf = 0;
    const look = () => {
      raf = 0;
      setSolid(scrollY > 12);
      // the section under the bar's middle line decides its tone; the chapter under the screen's upper third is "here"
      const at = (y) => document.elementsFromPoint(innerWidth / 2, y).map((el) => el.closest('[data-tone]')).find(Boolean);
      setTone(at(32)?.dataset.tone ?? 'night');
      const chapter = document.elementsFromPoint(innerWidth / 2, innerHeight * 0.34).map((el) => el.closest('[data-chapter]')).find(Boolean);
      setHere(chapter?.dataset.chapter ?? null);
    };
    const on = () => { if (!raf) raf = requestAnimationFrame(look); };
    look();
    addEventListener('scroll', on, { passive: true });
    addEventListener('resize', on);
    return () => { removeEventListener('scroll', on); removeEventListener('resize', on); cancelAnimationFrame(raf); };
  }, []);

  return (
    <header className={cx(s.bar, tone === 'day' ? 'day' : 'night')} data-over={tone} data-solid={solid || undefined}>
      <div className={s.inner}>
        <a href="#top" className={s.logo} aria-label={t('nav.home')}><Logo size={26} /></a>
        <nav className={s.links} aria-label={t('nav.menu')}>
          {LINKS.map(([id, key]) => (
            <a key={id} href={`#${id}`} data-here={here === id || undefined}>{t(`nav.${key}`)}</a>
          ))}
        </nav>
        <div className={s.end}>
          <a href={SITE.repo} className={s.github} target="_blank" rel="noopener noreferrer" aria-label={t('nav.github')} title={t('nav.github')}>
            <GitHubMark size={18} />
          </a>
          <span onPointerEnter={() => lang === 'en' && loadChineseFonts()}>
            <Segmented size="sm" label={t('nav.language')} value={lang} onChange={setLang}
              options={LANGS.map((l) => ({ value: l.id, label: l.label }))} className={s.lang} />
          </span>
          <Button as="a" href="#download" variant="primary" size="sm" icon="download" className={s.get}>
            <span className={s.getLabel}>{t('nav.download')}</span>
          </Button>
        </div>
      </div>
    </header>
  );
}
