// GPU acceleration: this gallery's switch, and the NVIDIA runtime it needs. The runtime belongs to the installation —
// every gallery shares it — so it is set up once: a check finds the cards that can run the models (and says why when
// none can), one is chosen, the runtime for it is downloaded and tested on that card, and GPU acceleration turns on.
// Afterwards it can be downloaded again (for the same card or another) or removed. Settings and the index page's
// Models tab both show this block.
import { useEffect, useRef, useState } from 'react';
import { gpuActions, settingsActions, useGpuSetup, useSetting } from '../../../bridge/index.js';
import { useT } from '../../../i18n/index.jsx';
import { useFormat } from '../../lib/format.js';
import { Icon } from '../../icons/Icon.jsx';
import { Button, IconButton, Switch } from '../../components/controls.jsx';
import { Dialog, Tooltip } from '../../components/overlay.jsx';
import { ProgressBar, Skeleton, toast } from '../../components/feedback.jsx';
import { Block } from '../settings/Block.jsx';
import { CardGlyph } from './CardGlyph.jsx';
import s from './GpuSetting.module.css';

// Kept while the page is open: the card chosen last, the task started here and the card it is for (so that card's
// row shows the progress), and the failures put aside.
let chosenBefore = null;
let startedHere = { taskId: null, deviceId: null };
const dismissed = new Set();

const GIB = 1024 ** 3;
// problems that belong to one card; the others are the computer's, said once above the cards
const PER_CARD = new Set(['compute', 'device']);
const memory = (bytes, fmt) => (!bytes ? null : bytes >= GIB ? `${Math.round(bytes / GIB)} GB` : fmt.bytes(bytes));

export function GpuSetting() {
  const t = useT();
  const setup = useGpuSetup();
  const on = !!useSetting('gpu');
  const switchRef = useRef(null);
  const [nudge, setNudge] = useState(0);
  // the runtime comes first: until it is there, pressing the switch points the way to it
  const locked = !on && !setup.canTurnOn;
  const flip = (next) => {
    if (!locked) { settingsActions.update({ gpu: next }); return; }
    switchRef.current?.animate(
      [{ translate: '0' }, { translate: '3px' }, { translate: '-3px' }, { translate: '2px' }, { translate: '0' }],
      { duration: 360, easing: 'ease-out' },
    );
    setNudge((n) => n + 1);
  };
  return (
    <Block icon="gpu" title={t('gpu.title')} desc={t('gpu.desc')}
      control={(
        <Tooltip label={locked ? t('gpu.locked') : null} placement="left">
          <Switch ref={switchRef} checked={on} label={t('gpu.title')} onChange={flip}
            aria-disabled={locked || undefined} className={locked ? s.locked : undefined} />
        </Tooltip>
      )}>
      <Bench setup={setup} on={on} nudge={nudge} />
    </Block>
  );
}

/** The runtime's state, in whichever form fits: one statement (nothing set up, checking, unavailable) or the cards. */
function Bench({ setup, on, nudge }) {
  const t = useT();
  const { phase, status, failure } = setup;
  const [confirm, setConfirm] = useState(null);       // { kind: 'redownload' | 'switch' | 'remove', device }
  const [, forget] = useState(0);
  const primary = useRef(null);
  // the switch was pressed before there was a runtime: light up the step that leads to it
  useEffect(() => {
    const el = primary.current;
    if (!nudge || !el) return;
    el.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    // keyframes need plain colours to blend between: read the starlight as rgb() first
    const probe = el.appendChild(document.createElement('i'));
    probe.style.color = 'var(--star)';
    const [r, g, b] = getComputedStyle(probe).color.match(/[\d.]+/g);
    probe.remove();
    const alpha = (a) => `rgba(${r}, ${g}, ${b}, ${a})`;
    el.animate(
      [{ boxShadow: `0 0 0 0 ${alpha(0.6)}` }, { boxShadow: `0 0 0 12px ${alpha(0)}` }],
      { duration: 900, easing: 'cubic-bezier(.22,1,.36,1)', iterations: 2 },
    );
  }, [nudge]);
  // a check with cards already listed (or a runtime in place) keeps the cards in view and scans them
  const cards = status.installed || status.devices.length > 0 || phase === 'installing' || phase === 'removing';
  const hero = phase === 'idle' || phase === 'unavailable' || (phase === 'checking' && !cards);
  const shownFailure = failure && !dismissed.has(failure.id) ? failure : null;
  return (
    <div className={s.bench} data-phase={phase}>
      {setup.broken && <Broken setup={setup} />}
      {shownFailure && (
        <Failure failure={shownFailure} setup={setup} onDismiss={() => { dismissed.add(shownFailure.id); forget((n) => n + 1); }} />
      )}
      {phase === 'unknown' && (
        <div className={s.panel}>
          <div className={s.hero}>
            <Skeleton className={s.skeletonGlyph} />
            <span className={s.heroText}><Skeleton className={s.skeletonLine} /><Skeleton className={s.skeletonShort} /></span>
          </div>
        </div>
      )}
      {hero && (setup.software
        ? <Unavailable setup={setup} primary={primary} />
        : <Hero key={phase === 'checking' ? 'idle' : phase} setup={setup} primary={primary} />)}
      {!hero && phase !== 'unknown' && <Cards setup={setup} on={on} primary={primary} onConfirm={setConfirm} />}
      <Confirm confirm={confirm} status={status} onClose={() => setConfirm(null)} />
      <span className="sr-only" aria-live="polite">
        {phase === 'checking' ? t('gpu.checking') : phase === 'installing' ? t('gpu.installing') : phase === 'removing' ? t('gpu.removing') : ''}
      </span>
    </div>
  );
}

// ------------------------------------------------------------------ starting things, and hearing how they went
function useStarters() {
  const t = useT();
  const [busy, setBusy] = useState(null);
  const say = (key, fallback) => { const text = t(key); return text === key ? fallback : text; };
  const run = async (kind, fn) => {
    setBusy(kind);
    const r = await fn();
    setBusy(null);
    if (!r.ok) toast(say(`tasks.errors.${r.error}`, r.message), { tone: 'warn' });
    return r;
  };
  // the task outlives this block (settings may close meanwhile): say how it ended
  const told = (kind, name) => ({ state, turned, step }) => {
    if (state === 'done') {
      if (kind === 'install') {
        toast(t(turned === 'on' ? 'gpu.toast.on' : 'gpu.toast.ready', { name }), {
          tone: 'ok', icon: 'gpu',
          action: turned === 'on' ? { label: t('common.undo'), onClick: () => settingsActions.update({ gpu: false }) } : undefined,
        });
      } else if (kind === 'redownload') toast(t('gpu.toast.again', { name }), { tone: 'ok', icon: 'gpu' });
      else if (kind === 'remove') toast(t(turned === 'off' ? 'gpu.toast.removedOff' : 'gpu.toast.removed'), { tone: 'ok', icon: 'trash' });
    } else if (state === 'failed' && kind !== 'check') {
      toast(t(`gpu.failed.${step}`), { tone: 'warn', icon: 'alert' });
    }
  };
  const setUp = (kind, device) => run(kind, async () => {
    chosenBefore = device.id;
    const r = await (kind === 'install' ? gpuActions.install : gpuActions.redownload)(device.id, { onSettled: told(kind, device.name) });
    if (r.ok) startedHere = { taskId: r.taskId, deviceId: device.id };
    return r;
  });
  return {
    busy,
    check: () => run('check', () => gpuActions.check()),
    install: (device) => setUp('install', device),
    redownload: (device) => setUp('redownload', device),
    remove: () => run('remove', () => gpuActions.remove({ onSettled: told('remove') })),
    cancel: async (taskId) => {
      const r = await gpuActions.cancel(taskId);
      if (!r.ok) toast(t(r.error === 'conflict' ? 'gpu.tooLate' : 'tasks.errors.' + r.error), { tone: 'warn' });
    },
  };
}

// ------------------------------------------------------------------ one statement: nothing set up, checking, no card found
function Hero({ setup, primary }) {
  const t = useT();
  const go = useStarters();
  const { phase, status, task } = setup;
  if (phase === 'unavailable') {
    return (
      <div className={s.panel}>
        <div className={s.hero}>
          <CardGlyph state="off" size={56} />
          <span className={s.heroText}>
            <span className={s.heroTitle}>{t('gpu.unavailable')}</span>
            <span className={s.reason} title={status.detail || undefined}>{t(`gpu.problems.${status.problem || 'device'}`, { count: 1 })}</span>
            <span className={s.heroSub}>{t('gpu.cpu')}</span>
          </span>
          <Button ref={primary} size="sm" icon="refresh" loading={go.busy === 'check'} onClick={go.check}>{t('gpu.checkAgain')}</Button>
        </div>
      </div>
    );
  }
  const checking = phase === 'checking';
  return (
    <div className={s.panel}>
      <div className={s.hero}>
        <CardGlyph state={checking ? 'scan' : 'idle'} size={56} />
        <span className={s.heroText}>
          <span className={s.heroTitle} key={phase}>{t(checking ? 'gpu.checking' : 'gpu.intro')}</span>
          <span className={s.heroSub}>{t('gpu.checkWhat')}</span>
        </span>
        {checking
          ? <IconButton icon="close" size="sm" label={t('gpu.stopCheck')} onClick={() => go.cancel(task.id)} />
          : <Button ref={primary} variant="primary" size="sm" icon="search" loading={go.busy === 'check'} onClick={go.check}>{t('gpu.check')}</Button>}
      </div>
    </div>
  );
}

// ------------------------------------------------------------------ cards found, none usable: why, and what to do
const MARK = { ok: 'check', old: 'chevron-up' };

/**
 * NVIDIA cards were found, but none can run the models. When the computer's NVIDIA software is the reason, the cards
 * are shown as found (nothing is wrong with them) and the software the models need is listed part by part — driver,
 * CUDA, cuDNN 9, in the order they are installed — with what to install or update. When the cards are the reason, they
 * say why, and the same list shows the software in place.
 */
function Unavailable({ setup, primary }) {
  const t = useT();
  const fmt = useFormat();
  const go = useStarters();
  const { status, software, phase, task } = setup;
  // checked again: the cards stay and are scanned; the list waits for the new result
  const checking = phase === 'checking';
  const card = software.cause === 'card';
  const many = status.rejected.length > 1 ? 'many' : 'one';
  const firstGap = software.parts.findIndex((p) => p.state !== 'ok');
  return (
    <div className={`${s.panel} ${s.found}`} data-checking={checking || undefined}>
      <header className={s.listHead}>
        <span className={s.listTitle}>{t('gpu.cards')}</span>
        <span className={s.checked} key={checking ? 'now' : status.checkedAt}>
          {checking ? t('gpu.checking') : status.checkedAt ? t('gpu.checked', { when: fmt.relative(status.checkedAt) }) : ''}
        </span>
        {checking && <IconButton icon="close" size="sm" label={t('gpu.stopCheck')} onClick={() => go.cancel(task.id)} />}
      </header>
      <div className={s.split}>
        <ul className={s.rows}>
          {status.rejected.map((d, i) => (card
            ? <Rejected key={d.ordinal} d={d} i={i} fmt={fmt} own />
            : (
              <li key={d.ordinal} className={s.row} style={{ '--i': i }} title={d.compute ? t('gpu.compute', { v: d.compute }) : undefined}>
                <CardGlyph state={checking ? 'scan' : 'ready'} size={44} />
                <span className={s.text}>
                  <span className={s.name}>{d.name || t('gpu.cardN', { n: d.ordinal + 1 })}</span>
                  <span className={`${s.meta} num`}>{memory(d.memory, fmt) ?? ' '}</span>
                </span>
                <span className={s.pill} data-found=""><Icon name="check" size={12} stroke={2.2} />{t('gpu.found')}</span>
              </li>
            )))}
        </ul>
        <section className={s.needs} aria-label={t('gpu.needs.title')}>
          <p className={s.lead}>{t(`gpu.needs.lead.${software.cause}.${many}`)}</p>
          <ol className={s.parts}>
            {software.parts.map((p, i) => (
              <li key={p.id} className={s.part} data-state={p.state} data-first={i === firstGap || undefined}
                data-past={(firstGap >= 0 && i > firstGap) || undefined} style={{ '--i': i }}>
                <span className={s.mark} aria-hidden="true"><Icon name={MARK[p.state] ?? 'close'} size={11} stroke={2.4} /></span>
                <span className={s.partName}>{partName(t, p)}</span>
                <span className={s.partState}>{partState(t, p)}</span>
              </li>
            ))}
          </ol>
        </section>
      </div>
      <footer className={s.foot}>
        <span className={s.fix}>
          {!card && <span className={s.fixText}>{fixSentence(t, software.parts)}</span>}
          <span className={s.cpu}>{t(card ? 'gpu.cpu' : 'gpu.until')}</span>
        </span>
        <Button ref={primary} size="sm" icon="refresh" loading={go.busy === 'check' || checking} onClick={go.check}>{t('gpu.checkAgain')}</Button>
      </footer>
    </div>
  );
}

const partName = (t, p) => (p.id === 'cuda' && p.version ? t('gpu.parts.cudaV', { v: p.version }) : t(`gpu.parts.${p.id}`));

function partState(t, p) {
  if (p.id === 'driver' && p.state === 'ok') return p.version ? t('gpu.partStates.supports', { v: p.version }) : t('gpu.partStates.ok');
  if (p.id === 'driver' && p.state === 'old') return t('gpu.partStates.driverOld', { v: p.version ?? '?' });
  if (p.id === 'cudnn' && p.state === 'ok' && p.version) return t('gpu.partStates.forCuda', { v: p.version });
  if (p.state === 'unsupported') return t('gpu.partStates.unsupported', { v: p.version ?? '?' });
  if (p.id === 'cuda' && p.state === 'old') return t('gpu.partStates.cudaOld');
  return t(`gpu.partStates.${p.state}`);
}

/** What to install or update, said once: "Install CUDA and cuDNN 9, then check again." */
function fixSentence(t, parts) {
  const groups = { update: [], install: [], reinstall: [] };
  const cuda = parts.find((p) => p.id === 'cuda');
  for (const p of parts) {
    if (p.state === 'ok') continue;
    if (p.id === 'driver') groups.update.push(t('gpu.fix.driver'));
    else if (p.id === 'cuda' && p.state === 'old') groups.update.push(t('gpu.fix.cudaOld'));
    else if (p.id === 'cuda') groups.install.push(p.version ? t('gpu.fix.cudaV', { v: p.version }) : t('gpu.fix.cuda'));
    else if (p.state === 'unsupported') groups.install.push(t('gpu.fix.cudnnAny'));
    else {
      // cuDNN goes with one CUDA: the one it was built for, else the single CUDA installed
      const v = p.version ?? (cuda.state === 'ok' && /^\d+$/.test(String(cuda.version)) ? cuda.version : null);
      groups[p.state === 'incomplete' ? 'reinstall' : 'install'].push(v ? t('gpu.fix.cudnnFor', { v }) : t('gpu.fix.cudnn'));
    }
  }
  const what = Object.entries(groups).filter(([, list]) => list.length)
    .map(([verb, list]) => t(`gpu.fix.${verb}`, { list: list.join(t('gpu.fix.and')) })).join(t('gpu.fix.also'));
  const sentence = t('gpu.fix.sentence', { what });
  return sentence.charAt(0).toUpperCase() + sentence.slice(1);
}

/** A card the check found but the models can't run on; `own` says why when the reason is the card's own. */
function Rejected({ d, i, fmt, own }) {
  const t = useT();
  const why = PER_CARD.has(d.problem) ? t(`gpu.cardProblems.${d.problem}`) : t(`gpu.problems.${d.problem}`, { count: 1 });
  return (
    <li className={s.row} data-off="" style={{ '--i': i }} title={d.detail || undefined}>
      <CardGlyph state="off" size={44} />
      <span className={s.text}>
        <span className={s.name}>{d.name || t('gpu.cardN', { n: d.ordinal + 1 })}</span>
        <span className={`${s.meta} num`}>{memory(d.memory, fmt) ?? ' '}</span>
      </span>
      {own && <span className={s.why}>{why}</span>}
    </li>
  );
}

// ------------------------------------------------------------------ the cards: choosing, installing, ready, removing
function Cards({ setup, on, primary, onConfirm }) {
  const t = useT();
  const fmt = useFormat();
  const go = useStarters();
  const { phase, status, task } = setup;
  const installed = status.installation;
  // the card chosen last — by a radio, or by setting up (or switching to) it — is offered first again
  const [, chose] = useState(0);
  const devices = status.devices;
  // the installed card leads; with no check since Prism started it is known only by its installation
  const rows = [...devices];
  if (installed && !devices.some((d) => d.id === installed.deviceId)) {
    rows.unshift({ id: installed.deviceId, name: installed.name, cuda: installed.cuda, runtime: installed.runtime, download: installed.download, known: false });
  } else if (installed) {
    rows.sort((a, b) => (b.id === installed.deviceId) - (a.id === installed.deviceId));
  }
  const pick = gpuActions.preferredDevice(devices, { installedId: installed?.deviceId, chosenId: chosenBefore });
  const selected = devices.find((d) => d.id === pick) ?? null;
  // the card the runtime is being downloaded for: the one chosen here, else the one the task names
  let target = null;
  if (phase === 'installing') {
    target = (startedHere.taskId === task.id && rows.find((d) => d.id === startedHere.deviceId))
      || rows.find((d) => d.name && d.name === task.label) || null;
    if (!target) rows.unshift(target = { id: 'pending', name: task.label ?? '', placeholder: true });
  }
  // while the cards are checked again, they stay where they are and what they lead to waits
  const checking = phase === 'checking';
  const view = checking ? (installed ? 'ready' : 'choose') : phase;
  const choosing = view === 'choose' && devices.length > 1 && !checking;
  const choose = (id) => { chosenBefore = id; chose((n) => n + 1); };
  const onKey = (e) => {
    const step = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 }[e.key];
    if (!choosing || !step) return;
    e.preventDefault();
    const next = devices[(devices.findIndex((d) => d.id === pick) + step + devices.length) % devices.length];
    choose(next.id);
    e.currentTarget.querySelector(`[data-id="${CSS.escape(next.id)}"]`)?.focus();
  };
  return (
    <div className={`${s.panel} ${s.cards}`} data-phase={phase}>
      <div className={s.list}>
        <header className={s.listHead}>
          <span className={s.listTitle}>{t('gpu.cards')}</span>
          <span className={s.checked} key={checking ? 'now' : status.checkedAt}>
            {checking ? t('gpu.checking') : status.checkedAt ? t('gpu.checked', { when: fmt.relative(status.checkedAt) }) : ''}
          </span>
          <Tooltip label={t('gpu.checkAgain')} placement="left">
            <button type="button" className={s.recheck} data-turning={checking || undefined} aria-label={t('gpu.checkAgain')}
              disabled={checking || phase === 'installing' || phase === 'removing' || go.busy === 'check'} onClick={go.check}>
              <Icon name="refresh" size={14} />
            </button>
          </Tooltip>
        </header>
        <ul className={s.rows} role={choosing ? 'radiogroup' : undefined} aria-label={choosing ? t('gpu.cards') : undefined} onKeyDown={onKey}>
          {rows.map((d, i) => (
            <CardRow key={d.id} d={d} i={i} view={view} checking={checking} on={on} task={task} fmt={fmt}
              installed={installed?.deviceId === d.id && phase !== 'installing'} target={target === d}
              selected={view === 'choose' && d.id === pick} choosing={choosing}
              onChoose={() => choose(d.id)} onSwitch={() => onConfirm({ kind: 'switch', device: d })} />
          ))}
          {status.rejected.map((d, i) => (
            <Rejected key={`r${d.ordinal}`} d={d} i={rows.length + i} fmt={fmt} own />
          ))}
        </ul>
      </div>
      <Foot setup={setup} view={view} waiting={checking} on={on} selected={selected} target={target} go={go} primary={primary} onConfirm={onConfirm} />
    </div>
  );
}

/**
 * A card. Choosing: a radio (when there is more than one). Installing: the card being set up shows the download along
 * its edge and runs the test with its fan. Ready: the installed card says whether it is in use; another usable card
 * offers itself instead.
 */
function CardRow({ d, i, view, checking, on, task, fmt, installed, target, selected, choosing, onChoose, onSwitch }) {
  const t = useT();
  const lit = installed && on && view === 'ready';
  const glyph = d.placeholder ? 'idle' : checking ? 'scan' : target && task?.stage === 'verifying' ? 'test' : 'ready';
  const meta = [memory(d.memory, fmt), d.cuda && t('gpu.cuda', { n: d.cuda })].filter(Boolean).join(' · ');
  const body = (
    <>
      {choosing && <span className={s.radio} aria-hidden="true" />}
      <CardGlyph state={glyph} lit={lit} size={44} />
      <span className={s.text}>
        <span className={s.name}>{d.name || t('gpu.unnamed')}</span>
        <span className={`${s.meta} num`} title={d.compute ? t('gpu.compute', { v: d.compute }) : undefined}>{meta || ' '}</span>
      </span>
    </>
  );
  if (choosing) {
    return (
      <li className={s.item} style={{ '--i': i }}>
        <button type="button" role="radio" aria-checked={selected} tabIndex={selected ? 0 : -1} data-id={d.id}
          className={s.row} data-selected={selected || undefined} onClick={onChoose}>{body}</button>
      </li>
    );
  }
  return (
    <li className={s.row} style={{ '--i': i }} data-selected={(view === 'choose' && selected) || undefined} data-target={target || undefined}
      data-dim={(view === 'installing' && !target) || (view === 'removing' && !installed) || undefined}
      data-going={(view === 'removing' && installed) || undefined}>
      {body}
      {installed && (view === 'ready' || view === 'removing') && (
        <span className={s.pill} data-on={lit || undefined}>{lit && <i />}{t(lit ? 'gpu.inUse' : 'gpu.installed')}</span>
      )}
      {view === 'ready' && !installed && d.known !== false && !checking && (
        <button type="button" className={s.use} onClick={onSwitch}>{t('gpu.useCard')}<Icon name="arrow-right" size={13} /></button>
      )}
      {target && task?.stage === 'downloading' && task.total > 0 && (
        <ProgressBar value={task.processed} max={task.total} className={s.edge} />
      )}
    </li>
  );
}

/** Where the cards lead: the download and its size, its progress, or what can be done with the runtime in place. */
function Foot({ setup, view, waiting, on, selected, target, go, primary, onConfirm }) {
  const t = useT();
  const fmt = useFormat();
  const { status, task } = setup;
  const installed = status.installation;
  if (view === 'choose') {
    return (
      <footer className={s.foot}>
        <span className={s.package}>
          <Icon name="download" size={16} className={s.packageIcon} />
          <span className={s.packageText}>
            <span className={s.packageName}>{selected ? t('gpu.runtime', { v: selected.runtime }) : ' '}</span>
            <span className={`${s.packageSize} num`}>{selected ? t('gpu.downloadSize', { size: fmt.bytes(selected.download) }) : ' '}</span>
          </span>
        </span>
        <Button ref={primary} variant="primary" size="sm" loading={go.busy === 'install'} disabled={!selected || waiting} onClick={() => go.install(selected)}>
          {t(on ? 'gpu.download' : 'gpu.downloadOn')}
        </Button>
      </footer>
    );
  }
  if (view === 'installing') {
    const stage = task.state === 'queued' ? 'queued' : ['downloading', 'verifying'].includes(task.stage) ? task.stage : 'preparing';
    const down = stage === 'downloading' && task.total > 0;
    const runtime = target?.runtime ?? installed?.runtime;
    return (
      <footer className={s.foot} data-progress="">
        <span className={s.progress}>
          <span className={s.stageLine}>
            <span className={s.stage} key={stage}>
              {stage === 'downloading' ? t(runtime ? 'gpu.stages.downloading' : 'gpu.stages.downloadingPlain', { v: runtime })
                : stage === 'verifying' ? t('gpu.stages.verifying', { name: target?.name || t('gpu.unnamed') })
                  : t(`gpu.stages.${stage}`)}
            </span>
            {down && (
              <span className={`${s.bytes} num`}>
                {t('gpu.bytes', { done: fmt.bytes(task.processed), total: fmt.bytes(task.total) })}
                <b>{Math.floor((task.processed / task.total) * 100)}%</b>
              </span>
            )}
          </span>
          <ProgressBar value={task.processed} max={task.total || 1} indeterminate={!down} className={s.bar} />
        </span>
        <IconButton icon="close" size="sm" label={t('gpu.stop')} onClick={() => go.cancel(task.id)} />
      </footer>
    );
  }
  if (view === 'removing') {
    return (
      <footer className={s.foot} data-progress="">
        <span className={s.progress}>
          <span className={s.stage}>{t('gpu.removing')}</span>
          <ProgressBar value={0} indeterminate className={s.bar} />
        </span>
      </footer>
    );
  }
  // ready: the runtime in place
  return (
    <footer className={s.foot}>
      <span className={s.package}>
        <Icon name="check-circle" size={16} className={s.packageIcon} data-ok="" />
        <span className={s.packageText}>
          <span className={s.packageName}>{installed ? t('gpu.runtime', { v: installed.runtime }) : ' '}</span>
          <span className={`${s.packageSize} num`}>{installed ? t('gpu.onDisk', { size: fmt.bytes(installed.bytes) }) : ' '}</span>
        </span>
      </span>
      <span className={s.actions}>
        <Button variant="ghost" size="sm" icon="refresh" disabled={waiting}
          onClick={() => onConfirm({ kind: 'redownload', device: { id: installed.deviceId, name: installed.name, download: installed.download } })}>
          {t('gpu.redownload')}
        </Button>
        <Button variant="ghost" size="sm" icon="trash" className={s.remove} disabled={waiting} onClick={() => onConfirm({ kind: 'remove' })}>
          {t('gpu.remove')}
        </Button>
      </span>
    </footer>
  );
}

// ------------------------------------------------------------------ notices
/** GPU acceleration is on for this gallery but can't run: no runtime yet, or the models report the GPU unavailable. */
function Broken({ setup }) {
  const t = useT();
  return (
    <div className={s.notice} data-tone="warn" role="status">
      <Icon name="alert" size={15} />
      <span className={s.noticeText}>{t(setup.status.installed ? 'gpu.broken.failing' : 'gpu.broken.missing')}</span>
      <button type="button" className={s.noticeAction} onClick={() => settingsActions.update({ gpu: false })}>{t('gpu.turnOff')}</button>
    </div>
  );
}

/** The last GPU task failed: what went wrong, and doing it again. */
function Failure({ failure, setup, onDismiss }) {
  const t = useT();
  const go = useStarters();
  const { status } = setup;
  const retry = () => {
    if (failure.action === 'check') return go.check();
    if (failure.action === 'remove') return go.remove();
    // downloading again removes the old runtime first: if it is gone, what is left is a first installation
    const installed = status.installation;
    const device = status.devices.find((d) => d.id === chosenBefore) ?? status.devices.find((d) => d.name === failure.name)
      ?? status.devices[0] ?? (installed && { id: installed.deviceId, name: installed.name });
    if (!device) return go.check();
    return installed ? go.redownload(device) : go.install(device);
  };
  return (
    <div className={s.notice} data-tone="warn" role="status">
      <Icon name="alert" size={15} />
      <span className={s.noticeText}>{t(`gpu.failed.${failure.step}`)}</span>
      <button type="button" className={s.noticeAction} disabled={!!go.busy} onClick={retry}>{t('common.retry')}</button>
      <IconButton icon="close" size="sm" label={t('common.close')} className={s.noticeClose} onClick={onDismiss} tip={false} />
    </div>
  );
}

// ------------------------------------------------------------------ asking first
/** Downloading again and switching cards delete the runtime first, removing deletes it: each asks once. */
function Confirm({ confirm, status, onClose }) {
  const t = useT();
  const fmt = useFormat();
  const go = useStarters();
  const [shown, setShown] = useState(confirm);
  if (confirm && confirm !== shown) setShown(confirm);
  const kind = shown?.kind ?? 'redownload';
  const device = shown?.device;
  const size = fmt.bytes((kind === 'remove' ? status.installation?.bytes : device?.download) ?? 0);
  const act = async () => {
    const r = kind === 'remove' ? await go.remove() : await go.redownload(device);
    if (r.ok) onClose();
  };
  return (
    <Dialog open={!!confirm} onClose={onClose} size="sm" title={t(`gpu.confirm.${kind}.title`, { name: device?.name ?? '' })}
      footer={<>
        <Button variant="ghost" onClick={onClose}>{t('common.cancel')}</Button>
        <Button variant={kind === 'remove' ? 'danger' : 'primary'} icon={kind === 'remove' ? 'trash' : 'refresh'} loading={!!go.busy} onClick={act} data-autofocus>
          {t(`gpu.confirm.${kind}.action`)}
        </Button>
      </>}>
      <p className={s.confirmText}>{t(`gpu.confirm.${kind}.body`, { name: device?.name || t('gpu.unnamed'), size })}</p>
    </Dialog>
  );
}
