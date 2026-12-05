// The app's controls, as the product views on the page use them: buttons, a segmented choice, a switch.
import { useLayoutEffect, useRef, useState } from 'react';
import { Icon } from '../icons/Icon.jsx';
import { cx } from '../lib/hooks.js';
import s from './controls.module.css';

export function Button({ as: Tag = 'button', variant = 'secondary', size = 'md', icon, iconRight, children, className, ...rest }) {
  return (
    <Tag type={Tag === 'button' ? 'button' : undefined} className={cx(s.btn, s[variant], s[size], className)} {...rest}>
      {icon && <Icon name={icon} size={size === 'lg' ? 18 : 16} />}
      {children != null && <span>{children}</span>}
      {iconRight && <Icon name={iconRight} size={size === 'lg' ? 18 : 16} className={s.iconRight} />}
    </Tag>
  );
}

/** One of a few: the selected option sits on a raised indicator that slides between them. */
export function Segmented({ value, onChange, options, size = 'md', label, iconOnly, className }) {
  const wrap = useRef(null);
  const [ind, setInd] = useState(null);
  useLayoutEffect(() => {
    const el = wrap.current?.querySelector('[data-selected="true"]');
    setInd(el ? { left: el.offsetLeft, width: el.offsetWidth } : null);
  }, [value, options]);
  return (
    <div ref={wrap} className={cx(s.seg, s[`seg_${size}`], className)} role="radiogroup" aria-label={label}>
      {ind && <span className={s.segInd} style={{ transform: `translateX(${ind.left}px)`, width: ind.width }} />}
      {options.map((o) => (
        <button key={o.value} type="button" role="radio" aria-checked={o.value === value} aria-label={iconOnly ? o.label : undefined}
          title={iconOnly ? o.label : undefined} data-selected={o.value === value} className={s.segOpt} onClick={() => onChange(o.value)}>
          {o.icon && <Icon name={o.icon} size={16} />}
          {!iconOnly && <span>{o.label}</span>}
        </button>
      ))}
    </div>
  );
}

export function Switch({ on, onChange, label, size = 'md' }) {
  return (
    <button type="button" role="switch" aria-checked={on} aria-label={label} className={cx(s.switch, size === 'sm' && s.sw_sm, on && s.swOn)}
      onClick={() => onChange?.(!on)}>
      <span className={s.swKnob} />
    </button>
  );
}

export const Kbd = ({ children, className }) => <kbd className={cx(s.kbd, className)}>{children}</kbd>;
