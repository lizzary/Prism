// Warm the panel code during idle time. Fetch panel data on intent so opening a group
// doesn't also query every tag, snapshot and statistic in the gallery.
import { Component, useEffect, useReducer } from 'react';
import { prefetchBackup, prefetchExport, prefetchMcp, prefetchSearch, prefetchSettings, prefetchStats, prefetchTagIndex } from '../../bridge/index.js';
import { useOverlayStack, useOverlays } from '../../app/shell.jsx';

const load = {
  search: () => import('./search/SearchPalette.jsx'),
  tags: () => import('./tags/TagIndex.jsx'),
  settings: () => import('./settings/SettingsDialog.jsx'),
  groupEditor: () => import('./editors/GroupDialog.jsx'),
  colorGroups: () => import('./colors/ColorGroupsDialog.jsx'),
  export: () => import('./export/ExportSheet.jsx'),
  backup: () => import('./backup/BackupSheet.jsx'),
  mcp: () => import('./mcp/McpSheet.jsx'),
  index: () => import('./indexing/IndexSheet.jsx'),
  stats: () => import('./stats/StatsSheet.jsx'),
  welcome: () => import('./welcome/WelcomeDialog.jsx'),
};
const prefetch = {
  search: prefetchSearch, tags: prefetchTagIndex, settings: prefetchSettings, export: prefetchExport, backup: prefetchBackup, mcp: prefetchMcp, stats: prefetchStats,
};

const panels = {};          // name → component, once its code is in
const pending = {};         // name → promise while it loads
function fetchPanel(name) {
  if (!load[name]) return Promise.resolve();
  pending[name] ??= load[name]().then((m) => { panels[name] = m.default; }, () => { delete pending[name]; });
  return pending[name];
}

export function Overlays() {
  const stack = useOverlayStack();
  const { close } = useOverlays();
  const [, rerender] = useReducer((x) => x + 1, 0);

  useEffect(() => {
    const idle = window.requestIdleCallback ?? ((fn) => setTimeout(fn, 800));
    const id = idle(() => Object.keys(load).forEach(fetchPanel), { timeout: 1500 });
    const intent = (e) => {
      const name = e.target.closest?.('[data-overlay]')?.dataset.overlay;
      if (name) { prefetch[name]?.(); fetchPanel(name); }
    };
    document.addEventListener('pointerover', intent, { passive: true });
    document.addEventListener('focusin', intent);
    return () => {
      (window.cancelIdleCallback ?? clearTimeout)(id);
      document.removeEventListener('pointerover', intent);
      document.removeEventListener('focusin', intent);
    };
  }, []);

  // opened before its code arrived (a keyboard shortcut right after loading): it opens as soon as it is in
  useEffect(() => {
    let alive = true;
    for (const name of Object.keys(stack)) if (load[name] && !panels[name]) fetchPanel(name).then(() => { if (alive) rerender(); });
    return () => { alive = false; };
  }, [stack]);

  return Object.entries(stack).map(([name, entry]) => {
    const Panel = panels[name];
    return Panel && (
      <OverlayBoundary key={name} onError={() => close(name)} resetKey={entry.nonce}>
        <Panel open={entry.open} onClose={() => close(name)} onLeave={() => close(name, { leave: true })} {...entry.props}
          nonce={entry.nonce} handoff={!!entry.handoff} />
      </OverlayBoundary>
    );
  });
}

/** A failing overlay closes itself instead of taking the page down with it. */
class OverlayBoundary extends Component {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  componentDidCatch(error) { console.error(error); this.props.onError(); }
  componentDidUpdate(prev) { if (prev.resetKey !== this.props.resetKey && this.state.failed) this.setState({ failed: false }); }
  render() { return this.state.failed ? null : this.props.children; }
}
