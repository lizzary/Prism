// Prism's home page, drawn at the app's own size (1440 px wide) and scaled into the hero's window. The painting is
// not part of it: the hero lays the live painting under the band at the top, so this view leaves that band clear.
import { useMemo } from 'react';
import { useT } from '../i18n/index.jsx';
import { Icon } from '../icons/Icon.jsx';
import { LogoMark } from '../icons/Logo.jsx';
import { GROUPS, coverOf, coverRatio, filesOf, srcOf } from '../gallery/library.js';
import { justify } from '../lib/justify.js';
import s from './HomeWindow.module.css';

export const VW = 1440;            // the width the view is laid out at
const PAD = 64;

function greetingKey(h) {
  if (h < 5) return 'night';
  if (h < 11) return 'morning';
  if (h < 13) return 'noon';
  if (h < 18) return 'afternoon';
  if (h < 23) return 'evening';
  return 'night';
}

export function HomeWindow({ band }) {
  const { t } = useT();
  const hello = t(`app.greeting.${greetingKey(new Date().getHours())}`);
  const rows = useMemo(() => justify(GROUPS.map((g) => ({ id: g.key, ratio: coverRatio(g) })), { width: VW - 2 * PAD, target: 232, gap: 20, minRatio: 0.62, maxRatio: 2.3 }), []);
  const byKey = Object.fromEntries(GROUPS.map((g) => [g.key, g]));
  const last = filesOf('starry')[7];
  const random = filesOf('chara').slice(3, 6);
  const total = GROUPS.reduce((a, g) => a + g.count, 0);
  const ago = (d) => (d < 1 ? t('app.ago.today') : d < 2 ? t('app.ago.yesterday') : t('app.ago.days', { n: Math.floor(d) }));

  return (
    <div className={s.root} style={{ width: VW, '--band': `${band}px` }}>
      <header className={s.bar} data-part="bar">
        <span className={s.logo}><LogoMark size={26} /><b>Prism</b></span>
        <span className={s.search}><Icon name="search" size={16} /><span>{t('app.search')}</span><kbd>Ctrl K</kbd></span>
        <nav className={s.nav}>
          <span><Icon name="tags" size={17} />{t('app.tags')}</span>
          <span><Icon name="export" size={17} />{t('app.export')}</span>
          <span><Icon name="reindex" size={17} />{t('app.index')}</span>
          <span><Icon name="stats" size={17} />{t('app.stats2')}</span>
          <i />
          <span className={s.iconOnly}><Icon name="tasks" size={18} /></span>
          <span className={s.iconOnly}><Icon name="settings" size={18} /></span>
        </nav>
      </header>

      <div className={s.band} style={{ height: band }}>
        <div className={s.greet} data-part="greet">
          <h3 className={s.hello}>{hello}</h3>
          <p className={s.prompt}>{t('app.prompt')}</p>
        </div>
        <div className={s.cards} data-part="cards">
          <span className={s.last}>
            <img src={srcOf(last)} alt="" className={s.lastCover} style={{ aspectRatio: `${last.w} / ${last.h}` }} />
            <span className={s.lastBody}>
              <span className={s.kicker}><Icon name="history" size={13} />{t('app.lastViewed')}</span>
              <b>{t('data.groups.starry')}</b>
              <span className={s.where}>{t('app.position', { n: 8, total: byKey.starry.count })}<i><em style={{ width: '22%' }} /></i></span>
            </span>
            <Icon name="arrow-right" size={16} className={s.go} />
          </span>
          <span className={s.random}>
            <span className={s.fan}>
              {random.map((f, i) => <img key={f.id} src={srcOf(f)} alt="" style={{ '--k': i - 1 }} />)}
            </span>
            <span className={s.randomLabel}><Icon name="dice" size={16} />{t('app.random')}</span>
          </span>
        </div>
        <p className={s.stats} data-part="cards">
          <span>{t('app.stats', { groups: GROUPS.length, files: total.toLocaleString(), size: '8.4 GB' })}</span>
          <span className={s.week}><Icon name="sparkle" size={13} />{t('app.thisWeek', { n: 36 })}</span>
        </p>
      </div>

      <div className={s.paper} data-part="wall">
        <div className={s.groupBar}>
          <h3>{t('app.groups')}<span>{GROUPS.length}</span></h3>
          <span className={s.strip}>
            {GROUPS.map((g, i) => <img key={g.key} src={coverOf(g)} alt="" data-on={i < 4 || undefined} />)}
          </span>
          <span className={s.find}><Icon name="search" size={14} />{t('app.findGroup')}</span>
          <span className={s.ratio}><span data-on="true"><Icon name="ratio-natural" size={16} /></span><span><Icon name="ratio-square" size={16} /></span></span>
          <span className={s.newGroup}><Icon name="gallery-plus" size={16} />{t('app.newGroup')}</span>
        </div>
        <div className={s.wall}>
          {rows.map((row, r) => (
            <div key={r} className={s.row} style={{ height: row.height + 52 }}>
              {row.items.map((it) => {
                const g = byKey[it.id];
                return (
                  <span key={it.id} className={s.card} style={{ width: it.width }}>
                    <img src={coverOf(g)} alt="" style={{ height: row.height }} />
                    <b>{t(`data.groups.${g.key}`)}</b>
                    <small>{t('app.files', { n: g.count })} · {t('app.updated', { when: ago(g.days) })}</small>
                  </span>
                );
              })}
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}
