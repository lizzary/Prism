import { useT, LANGS } from '../i18n/index.jsx';
import { Logo } from '../icons/Logo.jsx';
import { Icon } from '../icons/Icon.jsx';
import { GitHubMark } from '../components/GitHubMark.jsx';
import { SITE } from '../site.js';
import s from './Footer.module.css';

const LINKS = ['organize', 'look', 'find', 'assistants', 'inside', 'download'];

export function Footer() {
  const { t, lang, setLang } = useT();
  return (
    <footer className={`${s.footer} night`}>
      <div className={s.inner}>
        <div className={s.brand}>
          <Logo size={24} />
          <p>{t('footer.tagline')}</p>
          <a href={SITE.repo} className={s.github} target="_blank" rel="noopener noreferrer"><GitHubMark size={16} />{t('footer.source')}</a>
        </div>
        <nav className={s.links} aria-label={t('nav.menu')}>
          {LINKS.map((id) => <a key={id} href={`#${id}`}>{t(`nav.${id}`)}</a>)}
        </nav>
        <div className={s.langs} role="group" aria-label={t('nav.language')}>
          <Icon name="language" size={16} />
          {LANGS.map((l) => <button key={l.id} type="button" data-on={l.id === lang || undefined} onClick={() => setLang(l.id)}>{l.name}</button>)}
        </div>
      </div>
      <div className={s.base}>
        <span>{t('footer.rights')}</span>
        <a href="#top"><Icon name="to-top" size={14} />{t('footer.top')}</a>
      </div>
    </footer>
  );
}
