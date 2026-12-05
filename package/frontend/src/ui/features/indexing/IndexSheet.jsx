// The index page: every file's index — its tags, its image index and its metadata — at a glance and file by file;
// indexing what waits, or whatever is chosen; indexing by itself (as files are uploaded, by rules); and the models that
// do the work. Its night sky holds the Prism mark, whose three rays are the three kinds of index (PrismBand).
// Opened from the top bar, a group's page (`groupId`), Settings, the reminders, and the re-index choice (`tab`).
import { useEffect, useState } from 'react';
import { indexActions, reminderActions, taskActions, useIndexOverview, useReminder } from '../../../bridge/index.js';
import { useT } from '../../../i18n/index.jsx';
import { useFormat } from '../../lib/format.js';
import { Icon } from '../../icons/Icon.jsx';
import { IconButton } from '../../components/controls.jsx';
import { Sheet } from '../../components/overlay.jsx';
import { NightTabs } from '../../components/NightTabs.jsx';
import { toast } from '../../components/feedback.jsx';
import { ModelPicker } from '../models/ModelPicker.jsx';
import { GpuSetting } from '../gpu/GpuSetting.jsx';
import { PrismBand } from './PrismBand.jsx';
import { IndexFiles } from './IndexFiles.jsx';
import { AutoIndexing } from './AutoIndexing.jsx';
import s from './IndexSheet.module.css';

const TABS = ['files', 'auto', 'models'];

export default function IndexSheet({ open, onClose, onLeave, nonce, handoff, tab: startTab, groupId: startGroup }) {
  const t = useT();
  const fmt = useFormat();
  const overview = useIndexOverview();
  const [tab, setTab] = useState(startTab ?? 'files');
  const [groupId, setGroupId] = useState(startGroup ?? null);
  const [focus, setFocus] = useState(null);           // { kind, state }: the part of a ray pressed
  const [starting, setStarting] = useState(false);
  useEffect(() => {
    if (!open) return;
    setTab(startTab ?? 'files');
    setGroupId(startGroup ?? null);
    setFocus(null);
  }, [open, nonce]); // eslint-disable-line react-hooks/exhaustive-deps
  // here, a reminder has done its work
  const reminder = useReminder();
  useEffect(() => { if (open && reminder) reminderActions.dismiss(reminder.id); }, [open, reminder?.id]); // eslint-disable-line react-hooks/exhaustive-deps

  const indexWaiting = async () => {
    setStarting(true);
    const r = await indexActions.indexWaiting();
    setStarting(false);
    if (r.ok) toast(t('index.started', { n: fmt.number(r.files), count: r.files }), { tone: 'ok', icon: 'reindex' });
    else toast(t(`tasks.errors.${r.error}`), { tone: 'warn' });
  };
  const focusOn = (f) => { setFocus(f); setTab('files'); };

  return (
    <Sheet open={open} onClose={onClose} label={t('index.title')} className={s.frame} handoff={handoff}>
      <div className={s.sheet}>
        <div className={`${s.night} theme-night`}>
          <header className={s.head}>
            <span className={s.mark}><Icon name="reindex" size={18} /></span>
            <h2 className={s.title}>{t('index.title')}</h2>
            <NightTabs tabs={TABS.map((id) => ({ id, label: t(`index.tabs.${id}`) }))} value={tab} onChange={setTab} label={t('index.title')} />
            <IconButton icon="close" tone="art" label={t('common.close')} onClick={onClose} />
          </header>
          <PrismBand overview={overview} focus={tab === 'files' ? focus : null} onFocus={focusOn}
            onIndexWaiting={indexWaiting} onCancel={(id) => taskActions.cancel(id)} starting={starting} />
        </div>
        <div className={s.body}>
          {/* the files stay as they are (what is chosen, what is looked for) while another tab is open */}
          <div className={s.pane} hidden={tab !== 'files'}>
            <IndexFiles overview={overview} groupId={groupId} onGroup={(id) => { setGroupId(id); }} focus={focus} onFocus={setFocus}
              onLeave={onLeave} onModels={() => setTab('models')} />
          </div>
          {tab === 'auto' && <div className={s.pane} key="auto"><AutoIndexing overview={overview} /></div>}
          {tab === 'models' && (
            <div className={s.pane} key="models">
              <div className={s.models}>
                <div className={s.modelCols}>
                  <div><ModelPicker kind="tagging" /></div>
                  <div><ModelPicker kind="embedding" /></div>
                </div>
                <div className={s.gpu}><GpuSetting /></div>
              </div>
            </div>
          )}
        </div>
      </div>
    </Sheet>
  );
}
