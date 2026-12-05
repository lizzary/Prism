// Two languages, English first. `t('a.b', { n })` looks a key up (falling back to English) and fills {placeholders};
// a key may hold a list or an object as well as a string.
import { createContext, useCallback, useContext, useLayoutEffect, useMemo, useState } from 'react';
import { flushSync } from 'react-dom';
import en from './en.js';
import zh from './zh.js';

const DICTS = { en, 'zh-CN': zh };
export const LANGS = [{ id: 'en', label: 'EN', name: 'English' }, { id: 'zh-CN', label: '中文', name: '简体中文' }];
const KEY = 'prism.landing.lang';

const lookup = (dict, key) => key.split('.').reduce((v, k) => (v == null ? v : v[k]), dict);
const fill = (s, vars) => (vars ? s.replace(/\{(\w+)\}/g, (m, k) => (vars[k] ?? m)) : s);

const Ctx = createContext(null);

/** The Chinese faces load only once Chinese text is on the page; ask for them first so the switch never shows a fallback. */
function loadChineseFonts() {
  if (!document.fonts?.load) return Promise.resolve();
  const sample = '图库分组颜色';
  return Promise.race([
    Promise.all([document.fonts.load(`16px "Prism Rounded"`, sample), document.fonts.load(`16px "Prism Kai"`, sample)]),
    new Promise((r) => setTimeout(r, 900)),
  ]).catch(() => {});
}

export function I18nProvider({ children }) {
  const [lang, setLangState] = useState(() => (document.documentElement.lang === 'zh-CN' ? 'zh-CN' : 'en'));

  useLayoutEffect(() => {
    document.documentElement.lang = lang;
    document.title = DICTS[lang].meta.title;
    document.querySelector('meta[name="description"]')?.setAttribute('content', DICTS[lang].meta.description);
  }, [lang]);

  const setLang = useCallback(async (next) => {
    if (next === lang || !DICTS[next]) return;
    try { localStorage.setItem(KEY, next); } catch { /* private mode: not remembered */ }
    const url = new URL(location.href);
    if (url.searchParams.has('lang')) { url.searchParams.delete('lang'); history.replaceState(null, '', url); }
    if (next === 'zh-CN') await loadChineseFonts();
    const commit = () => flushSync(() => setLangState(next));
    const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
    if (document.startViewTransition && !reduce) document.startViewTransition(commit);
    else commit();
  }, [lang]);

  const value = useMemo(() => {
    const dict = DICTS[lang];
    const t = (key, vars) => {
      const v = lookup(dict, key) ?? lookup(en, key);
      if (v == null) return key;
      if (typeof v === 'string') return fill(v, vars);
      // { one, other }: an English plural, chosen by {n}
      if (vars && 'n' in vars && 'other' in v) return fill(vars.n === 1 ? v.one ?? v.other : v.other, vars);
      return v;
    };
    return { lang, setLang, t, zh: lang === 'zh-CN' };
  }, [lang, setLang]);

  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useT = () => useContext(Ctx);
export { loadChineseFonts };
