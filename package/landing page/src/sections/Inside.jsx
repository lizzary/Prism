// Under the hood: the one program behind it all, as it looks in its own terminal — and what it was measured to do
// with a library of a hundred thousand files.
import { useT } from '../i18n/index.jsx';
import { Section, Head, Wrap } from '../components/Section.jsx';
import { Reveal } from '../components/Reveal.jsx';
import { SITE } from '../site.js';
import { TerminalMark } from './TerminalMark.jsx';
import s from './Inside.module.css';

const STACK = ['Go', 'SQLite · FTS5', 'sqlite-vec', 'ONNX Runtime', 'FFmpeg', 'React', 'MCP'];
// the terminal's braille spinner (⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏), drawn as dots: each frame's dots 1–6 as bits
const SPIN = [0x0b, 0x19, 0x39, 0x38, 0x3c, 0x34, 0x26, 0x27, 0x07, 0x0f];
const DOTS = [[0, 0], [0, 1], [0, 2], [1, 0], [1, 1], [1, 2]];
function Spinner() {
  return (
    <svg viewBox="0 0 8 12" className={s.spin} aria-hidden="true">
      {SPIN.map((bits, i) => (
        <g key={i} style={{ '--i': i }}>{DOTS.map(([x, y], k) => (bits >> k) & 1 ? <circle key={k} cx={2 + x * 4} cy={2 + y * 4} r="1.15" /> : null)}</g>
      ))}
    </svg>
  );
}
const On = ({ children }) => <em className={s.on}><i />{children}</em>;

export function Inside() {
  const { t } = useT();
  const T = (k, v) => t(`inside.terminal.${k}`, v);
  return (
    <Section id="inside" tone="night" className={s.section}>
      <Wrap>
        <Head k="inside" />
        <Reveal className={s.terminal} margin="0px 0px -8% 0px">
          <div className={s.tabs}>{T('pages').map((p, i) => <span key={p} data-on={i === 0 || undefined}><b>{i + 1}</b> {p}</span>)}</div>
          <div className={s.top}>
            <TerminalMark />
            <div className={s.info}>
              <p><b>Prism</b><span className={s.dim}>{SITE.version}</span></p>
              <p><On>{T('running')}</On><span className={s.dim}>· {T('up')}</span></p>
              <p className={s.addr}><span className={s.label}>{T('here')}</span><u>http://127.0.0.1:6170</u><span className={s.dim}>{T('open')}</span></p>
              <p className={s.addr}><span className={s.label}>{T('lan')}</span><span>http://192.168.1.20:6170</span></p>
              <p className={s.switches}>
                <span>{T('server')} <On>{T('on')}</On></span><span>{T('password')} <On>{T('on')}</On></span><span>{T('mcp')} <On>{T('on')}</On><span className={s.dim}>· {T('keys')}</span></span>
              </p>
            </div>
          </div>
          <div className={s.panels}>
            <div>
              <h4>{T('gallery')}</h4>
              <p><span className={s.label}>{T('folder')}</span>D:\Prism\data</p>
              <p><span className={s.label}>{T('size')}</span>10.4 GB</p>
              <p><span className={s.label}>{T('files')}</span>{T('filesN', { n: '1,931' })}<span className={s.dim}>· {T('groupsN', { n: 12 })}</span></p>
            </div>
            <div>
              <h4>{T('engine')}</h4>
              <p><span className={s.label}>ONNX Runtime</span>1.26.0</p>
              <p><span className={s.label}>llama.cpp</span>1.1.1</p>
              <p><span className={s.label}>FFmpeg</span>9.1</p>
            </div>
          </div>
          <div className={s.tasks}>
            <h4>{T('tasks')} <span className={s.dim}>{T('nRunning')}</span></h4>
            <p className={s.task}>
              <Spinner />
              <b>{T('task')}</b>
              <span className={s.dim}>{t('data.groups.land')} · {T('kind')}</span>
              <span className={s.progress}><i /></span>
              <span className={s.count}>1,279 / 2,980</span>
            </p>
          </div>
          <div className={s.cmd}><span>›</span>{T('typeSlash')}</div>
          <div className={s.hint}>{T('hint')}</div>
        </Reveal>

        <Reveal as="ul" className={s.numbers}>
          {t('inside.numbers').map((n, i) => (
            <li key={i} className="r" style={{ '--i': i }}>
              <b className="num">{n.value}</b>
              <span>{n.label}</span>
            </li>
          ))}
        </Reveal>
        <div className={s.foot}>
          <ul className={s.stack}>{STACK.map((x) => <li key={x}>{x}</li>)}</ul>
          <p className={s.measured}>{t('inside.measured')}</p>
        </div>
      </Wrap>
    </Section>
  );
}
