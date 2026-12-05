import { gpuActions, useTasks, taskActions } from '../../../bridge/index.js';
import { useT } from '../../../i18n/index.jsx';
import { useFormat } from '../../lib/format.js';
import { Icon } from '../../icons/Icon.jsx';
import { Button, IconButton } from '../../components/controls.jsx';
import { ProgressBar, toast } from '../../components/feedback.jsx';
import s from './TasksPanel.module.css';

export const TYPE_ICON = {
  import: 'import', upload: 'upload', index: 'reindex', reindex: 'reindex', export: 'export', 'model-download': 'chip', download: 'download',
  snapshot: 'snapshot', 'snapshot-export': 'export', 'snapshot-import': 'import',
  'gpu-check': 'gpu', 'gpu-install': 'gpu', 'gpu-redownload': 'gpu', 'gpu-remove': 'gpu',
};
const WAITING = new Set(['preparing', 'connecting', 'scanning', 'reading']);
const isGpu = (task) => task.type.startsWith('gpu-');
/** Stages without a count to show: the bar runs on its own. (A new GPU runtime's test run is one of them.) */
const waiting = (task) => WAITING.has(task.stage) || (isGpu(task) && task.stage === 'verifying');

export function uploadIssues(t, entries = []) {
  const groups = new Map();
  for (const { name, reason } of entries) {
    if (!groups.has(reason)) groups.set(reason, []);
    groups.get(reason).push(name);
  }
  return Array.from(groups, ([reason, names]) => {
    const key = `group.uploadReasons.${reason}`;
    const message = t(key);
    return `${message === key ? reason : message} (${names.join(', ')})`;
  }).join(' · ');
}

export function useTaskText() {
  const t = useT();
  const fmt = useFormat();
  const amount = (task, n) => (task.unit === 'bytes' ? fmt.bytes(n) : fmt.number(n));
  const reason = code => {
    const key = `tasks.errors.${code}`;
    const message = t(key);
    return message === key ? code : message;
  };
  const counts = r => [
    r.skipped > 0 && t('tasks.result.skipped', { n: fmt.number(r.skipped) }),
    r.failed > 0 && t('tasks.result.failed', { n: fmt.number(r.failed) }),
  ];
  return {
    scope: (task) => {
      if (task.group) return task.group.name;
      const [first, ...rest] = task.groups ?? [];
      if (first) return rest.length ? t('tasks.scopeMany', { name: first.name, n: rest.length + 1, more: rest.length }) : first.name;
      return task.label ?? '';
    },
    progress: (task) => `${amount(task, task.processed)} / ${amount(task, task.total)}`,
    stage: (task) => t(isGpu(task) && task.stage === 'verifying' ? 'tasks.gpuTesting' : `tasks.stages.${task.stage}`),
    /** A re-index runs its kinds one after another: which one, of how many. */
    step: (task) => (task.kinds?.length > 1 && task.kinds.includes(task.stage) ? `${task.kinds.indexOf(task.stage) + 1}/${task.kinds.length}` : null),
    kinds: (task) => task.kinds?.map((k) => t(`tasks.kinds.${k}`)).join(' · ') || null,
    result: (task) => {
      const r = task.result;
      // a GPU task's result is the runtime's status: it says something only when the task finished
      if (!r || (isGpu(task) && task.state !== 'done')) return '';
      if (task.type === 'upload' || task.type === 'import') {
        return [
          t(`tasks.result.${task.type}`, { files: fmt.number(r.added) }),
          r.overwritten > 0 && t('group.uploadReplaced', { n: fmt.number(r.overwritten) }),
          uploadIssues(t, [...(r.skippedFiles ?? []), ...(r.failed ?? [])]),
        ].filter(Boolean).join(' · ');
      }
      if (task.type === 'export' || task.type === 'download') return [
        t(`tasks.result.${task.type}`, { files: fmt.number(r.files), size: fmt.bytes(r.bytes) }), ...counts(r),
      ].filter(Boolean).join(' · ');
      if (task.type === 'index' || task.type === 'reindex') return [
        t(`tasks.result.${task.type}`, { files: fmt.number(r.processed) }), ...counts(r),
        ...Object.entries(r.errors ?? {}).map(([kind, code]) => `${t(`tasks.kinds.${kind}`)} (${reason(code)})`),
      ].filter(Boolean).join(' · ');
      if (task.type === 'model-download') return t('tasks.result.model-download', { size: fmt.bytes(r.bytes) });
      if (task.type === 'gpu-check') {
        return r.available ? t('tasks.result.gpu-check', { n: fmt.number(r.devices.length), count: r.devices.length })
          : t(`gpu.problems.${r.problem || 'device'}`, { count: Math.max(1, r.rejected?.length ?? 0) });
      }
      if (task.type === 'gpu-install' || task.type === 'gpu-redownload') {
        return r.installation ? t('tasks.result.gpu-install', { runtime: r.installation.runtime, size: fmt.bytes(r.installation.download) }) : '';
      }
      if (task.type === 'gpu-remove') return t('tasks.result.gpu-remove');
      if (task.type === 'snapshot') return t('tasks.result.snapshot', { changes: fmt.number(r.changes) });
      if (task.type === 'snapshot-export') return t('tasks.result.snapshot-export', { count: fmt.number(r.count), file: r.file?.name ?? r.path?.split(/[\\/]/).pop() ?? '' });
      if (task.type === 'snapshot-import') return t('tasks.result.snapshot-import', { added: fmt.number(r.added) }) + (r.skipped ? t('tasks.result.importSkipped', { skipped: fmt.number(r.skipped) }) : '');
      return t(`tasks.result.${task.type}`, { files: fmt.number(r.files) });
    },
    error: (task) => {
      const { code, status, url } = task.error;
      if (isGpu(task)) return t(`gpu.failed.${gpuActions.step(task)}`);
      return [reason(code), status && `HTTP ${status}`, url,
        (task.type === 'upload' || task.type === 'import') &&
          uploadIssues(t, [...(task.result?.skippedFiles ?? []), ...(task.result?.failed ?? [])])].filter(Boolean).join(' · ');
    },
  };
}

export function TasksPanel() {
  const t = useT();
  const fmt = useFormat();
  const tasks = useTasks();
  const text = useTaskText();
  const running = tasks.filter((x) => x.state === 'running');
  const queued = tasks.filter((x) => x.state === 'queued');
  const history = tasks.filter((x) => ['done', 'failed', 'canceled'].includes(x.state)).sort((a, b) => (b.finishedAt ?? '').localeCompare(a.finishedAt ?? ''));

  const clear = async () => {
    const r = await taskActions.clearHistory();
    toast(t(r.ok ? 'tasks.cleared' : `tasks.errors.${r.error}`), { tone: r.ok ? 'ok' : 'warn' });
  };
  const cancel = async id => {
    const r = await taskActions.cancel(id);
    if (!r.ok) toast(t(`tasks.errors.${r.error}`), { tone: 'warn' });
  };

  const row = (task) => (
    <li key={task.id} className={s.task} data-state={task.state}>
      <span className={s.typeIcon}><Icon name={TYPE_ICON[task.type]} size={17} /></span>
      <div className={s.body}>
        <div className={s.line}>
          <span className={s.type}>{t(`tasks.types.${task.type}`)}</span>
          <span className={s.scope}>{text.scope(task)}</span>
        </div>
        {task.state === 'running' && (
          <>
            <div className={s.meta}>
              <span className={s.stage}>
                {text.stage(task)}
                {text.step(task) && <span className={`${s.step} num`}>{text.step(task)}</span>}
              </span>
              {task.total > 0 && !waiting(task) && <span className="num">{text.progress(task)}</span>}
            </div>
            <ProgressBar value={task.processed} max={task.total || 1} indeterminate={waiting(task)} className={s.bar} />
          </>
        )}
        {task.state === 'queued' && <div className={s.meta}><span>{text.kinds(task) ?? t('tasks.stages.queued')}</span><span>{t('tasks.positions', { n: task.queue })}</span></div>}
        {task.state === 'done' && <div className={s.meta}><span className={s.result}>{text.result(task)}</span><span className={s.time}>{fmt.relative(task.finishedAt)}</span></div>}
        {task.state === 'failed' && <div className={s.meta}><span className={s.error}><Icon name="alert" size={13} />{task.error ? text.error(task) : t('tasks.stages.failed')}</span><span className={s.time}>{fmt.relative(task.finishedAt)}</span></div>}
        {task.state === 'canceled' && <div className={s.meta}><span>{[t('tasks.stages.canceled'), text.result(task)].filter(Boolean).join(' · ')}</span><span className={s.time}>{fmt.relative(task.finishedAt)}</span></div>}
      </div>
      {(task.state === 'running' || task.state === 'queued') && (
        <IconButton icon="close" size="sm" label={t('tasks.cancel')} className={s.cancel} onClick={() => cancel(task.id)} />
      )}
    </li>
  );

  return (
    <div className={s.panel}>
      <header className={s.head}>
        <h3 className={s.title}>{t('tasks.title')}</h3>
        <Button variant="ghost" size="sm" icon="trash" disabled={!history.length} onClick={clear}>{t('tasks.clearHistory')}</Button>
      </header>
      <div className={s.scroll}>
        {!tasks.length && <div className={s.empty}><Icon name="check-circle" size={22} />{t('tasks.empty')}</div>}
        {running.length > 0 && <section><h4 className={s.section}>{t('tasks.running')}</h4><ul>{running.map(row)}</ul></section>}
        {queued.length > 0 && <section><h4 className={s.section}>{t('tasks.queued')}</h4><ul>{queued.map(row)}</ul></section>}
        {history.length > 0 && <section><h4 className={s.section}>{t('tasks.history')}</h4><ul>{history.map(row)}</ul></section>}
      </div>
    </div>
  );
}
