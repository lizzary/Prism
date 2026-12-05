// File-name rules for export and download templates (Windows semantics, since the app ships as an .exe).
//
// A template is a list of tokens:
//   { type: 'text', text }                    free text; '/' and '\' separate folders (export templates only)
//   { type: 'key', kind: 'agg' | 'data', id } a key that expands per file

/** Characters that can never appear in a file name. Separators are handled separately. */
const ILLEGAL = /[<>:"|?*\u0000-\u001f]/g;
const ILLEGAL_OR_SEP = /[<>:"|?*\\/\u0000-\u001f]/g;
const SEP = /[\\/]/;
const RESERVED = /^(con|prn|aux|nul|com[1-9]|lpt[1-9])(\..*)?$/i;

/** Remove the characters that cannot be typed into a template. `pathless` templates name a file and nothing more. */
export function stripIllegal(text, { pathless = false } = {}) {
  let removed = 0;
  const out = text.replace(pathless ? ILLEGAL_OR_SEP : ILLEGAL, () => { removed++; return ''; });
  return { text: out, removed };
}

/**
 * Structural problems of a template. Returns [{ code }]:
 *   empty · absolute · dotSegment · emptySegment · noFileName · reserved · trailingDot
 */
export function validateTemplate(tokens) {
  const errors = [];
  const add = (code) => { if (!errors.some((e) => e.code === code)) errors.push({ code }); };
  if (!tokens.length || tokens.every((t) => t.type === 'text' && !t.text.trim())) { add('empty'); return errors; }
  // keys become a placeholder, so segments of plain text can be checked
  const KEY = '\u0001';
  const shape = tokens.map((t) => (t.type === 'key' ? KEY : t.text)).join('');
  if (SEP.test(shape[0])) add('absolute');
  const segs = shape.split(SEP);
  segs.forEach((seg, i) => {
    const last = i === segs.length - 1;
    const text = seg.trim();
    if (!text) {
      if (i === 0 && SEP.test(shape[0])) return;            // already reported as absolute
      add(last ? 'noFileName' : 'emptySegment');
      return;
    }
    if (!seg.includes(KEY)) {
      if (text === '.' || text === '..') add('dotSegment');
      else if (RESERVED.test(text)) add('reserved');
      else if (/[. ]$/.test(seg) && !last) add('trailingDot');
    }
  });
  return errors;
}
