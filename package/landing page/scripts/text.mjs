// The characters the page writes: every character in the source (strings, copy, styles).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export const ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

/**
 * Punctuation that Chinese text sets in the Chinese face rather than the Latin one (a dash pair that joins, quotes and
 * ellipsis at full width): — ‘ ’ “ ” … (see 'Prism Rounded Punct' in src/styles/fonts.css).
 */
export const ZH_PUNCT = '\u2014\u2018\u2019\u201c\u201d\u2026';

/** CJK ideographs and radicals, CJK punctuation, compatibility forms and full-width marks. */
export const isCjk = (ch) => {
  const c = ch.codePointAt(0);
  return (c >= 0x2e80 && c <= 0x9fff) || (c >= 0xf900 && c <= 0xfaff) || (c >= 0xfe30 && c <= 0xfe4f) || (c >= 0xff00 && c <= 0xffef);
};

export function collectText(dir = path.join(ROOT, 'src')) {
  const out = new Set();
  const walk = (d) => {
    for (const e of fs.readdirSync(d, { withFileTypes: true })) {
      const p = path.join(d, e.name);
      if (e.isDirectory()) walk(p);
      else if (/\.(jsx?|css)$/.test(e.name)) for (const ch of fs.readFileSync(p, 'utf8')) if (ch.codePointAt(0) >= 0x20) out.add(ch);
    }
  };
  walk(dir);
  return out;
}
