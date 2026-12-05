// Words and pictures that settle in as they come on screen (once). Children can stagger with style={{ '--i': n }}.
import { useRef } from 'react';
import { useInView, cx } from '../lib/hooks.js';
import s from './Reveal.module.css';

export function Reveal({ as: Tag = 'div', className, children, margin = '0px 0px -12% 0px', ...rest }) {
  const ref = useRef(null);
  const seen = useInView(ref, { rootMargin: margin, once: true });
  return (
    <Tag ref={ref} className={cx(s.reveal, className)} data-in={seen || undefined} {...rest}>
      {children}
    </Tag>
  );
}
