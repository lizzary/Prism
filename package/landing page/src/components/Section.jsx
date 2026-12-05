// A chapter of the page: its ground (night or day paper) and the words that open it.
import { useRef } from 'react';
import { useT } from '../i18n/index.jsx';
import { Reveal } from './Reveal.jsx';
import { cx, useInView } from '../lib/hooks.js';
import s from './Section.module.css';

export function Section({ id, chapter = id, tone = 'night', className, children, ...rest }) {
  const ref = useRef(null);
  // a chapter far from the screen keeps still: its looping animations pause (base.css) until it comes near again
  const near = useInView(ref, { rootMargin: '25% 0px' });
  return (
    <section ref={ref} id={id} data-chapter={chapter} data-tone={tone} data-near={near || undefined}
      className={cx(s.section, tone === 'day' ? 'day' : 'night', s[tone], className)} {...rest}>
      {children}
    </section>
  );
}

/** The three rays of the mark, small: a chapter's sign. */
export function Rays({ className }) {
  return (
    <svg viewBox="0 0 22 12" width="22" height="12" className={className} aria-hidden="true">
      <path d="M1 7.2 8 6" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" opacity=".55" />
      <path d="M11 5.4 21 1.6" stroke="var(--ray-tag)" strokeWidth="1.6" strokeLinecap="round" />
      <path d="M11.4 6.4 21.2 6.4" stroke="var(--ray-look)" strokeWidth="1.6" strokeLinecap="round" />
      <path d="M11 7.4 21 11" stroke="var(--ray-meta)" strokeWidth="1.6" strokeLinecap="round" />
    </svg>
  );
}

/** kicker · title · body, from `${k}.kicker` etc. unless given. */
export function Head({ k, kicker, title, body, align = 'start', className, children, wide }) {
  const { t } = useT();
  const kk = kicker === false ? null : kicker ?? (k ? t(`${k}.kicker`) : null);
  return (
    <Reveal className={cx(s.head, s[align], wide && s.wide, className)}>
      {kk && <p className={cx(s.kicker, 'r')}><Rays />{kk}</p>}
      <h2 className={cx(s.title, 'r')} style={{ '--i': 1 }}>{title ?? t(`${k}.title`)}</h2>
      {(body ?? (k && t(`${k}.body`))) && <p className={cx(s.body, 'r')} style={{ '--i': 2 }}>{body ?? t(`${k}.body`)}</p>}
      {children}
    </Reveal>
  );
}

export const Wrap = ({ className, children, ...rest }) => <div className={cx(s.wrap, className)} {...rest}>{children}</div>;
