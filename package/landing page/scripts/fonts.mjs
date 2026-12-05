// Builds the web fonts the landing page ships: the project's three faces, cut down to what the page actually writes.
//
//   npm run fonts            (reads the full TTFs from ../frontend/font; set FONT_SRC to use another folder)
//
// The full Chinese faces are 15 MB and 26 MB — far too much for a landing page — so each face is subset to the
// characters found in src/ (the Kai face only to the lines set in it, see `kai` in src/i18n/zh.js), compressed to
// WOFF2 and written to src/assets/fonts with a coverage list that `npm run build` checks (scripts/check-fonts.mjs).
//
// All three faces are under the SIL Open Font License. A subset is a Modified Version, which may not carry a
// Reserved Font Name (LXGW WenKai declares one), so every subset is renamed in its name table; the copyright and
// licence records are kept as they are.
import fs from 'node:fs';
import path from 'node:path';
import subsetFont from 'subset-font';
import fontverter from 'fontverter';
import { collectText, isCjk, ZH_PUNCT, ROOT } from './text.mjs';
import zh from '../src/i18n/zh.js';

const SRC = process.env.FONT_SRC || path.join(ROOT, '../frontend/font');
const OUT = path.join(ROOT, 'src/assets/fonts');

const FACES = [
  { file: 'PlusJakartaSans-Variable.ttf', out: 'jakarta.woff2', family: 'Prism Landing Sans', text: latinText },
  { file: 'ResourceHanRoundedCN-Regular.ttf', out: 'rounded.woff2', family: 'Prism Landing Rounded', text: cjkText },
  { file: 'LXGWWenKai-Regular.ttf', out: 'kai.woff2', family: 'Prism Landing Kai', text: kaiText },
];

/** Basic Latin, Latin-1 and every other non-CJK character the page uses (arrows, dashes, ×, …). */
function latinText(all) {
  let s = '';
  for (let c = 0x20; c < 0x7f; c++) s += String.fromCharCode(c);
  for (let c = 0xa0; c <= 0xff; c++) s += String.fromCharCode(c);
  return s + [...all].filter((ch) => !isCjk(ch)).join('');
}
/** Every CJK character and full-width mark on the page, and the punctuation Chinese text takes from this face. */
function cjkText(all) {
  return [...all].filter((ch) => isCjk(ch) || ZH_PUNCT.includes(ch)).join('');
}
/** Only the lines set in the Kai face. */
function kaiText() {
  const out = new Set();
  const walk = (v) => {
    if (typeof v === 'string') for (const ch of v) out.add(ch);
    else if (v && typeof v === 'object') Object.values(v).forEach(walk);
  };
  walk(zh.kai);
  return [...out].filter(isCjk).join('');
}

// ------------------------------------------------------------------ the name table
const NAME_KEEP = new Set([0, 2, 5, 13, 14]);   // copyright, subfamily, version, licence, licence URL
const u16 = (b, o) => b.readUInt16BE(o);
const u32 = (b, o) => b.readUInt32BE(o);
const pad4 = (n) => (n + 3) & ~3;
function checksum(buf) {
  const b = Buffer.concat([buf, Buffer.alloc(pad4(buf.length) - buf.length)]);
  let sum = 0;
  for (let i = 0; i < b.length; i += 4) sum = (sum + b.readUInt32BE(i)) >>> 0;
  return sum;
}

/** A new 'name' table: the kept records as they were, and family / full / PostScript names under `family`. */
function nameTable(old, family) {
  const count = u16(old, 2), storage = u16(old, 4);
  const records = [];
  for (let i = 0; i < count; i++) {
    const o = 6 + i * 12;
    const [platform, encoding, language, id, length, offset] = [0, 2, 4, 6, 8, 10].map((k) => u16(old, o + k));
    if (NAME_KEEP.has(id)) records.push({ platform, encoding, language, id, bytes: old.subarray(storage + offset, storage + offset + length) });
  }
  const utf16 = (s) => { const b = Buffer.alloc(s.length * 2); for (let i = 0; i < s.length; i++) b.writeUInt16BE(s.charCodeAt(i), i * 2); return b; };
  const ps = family.replace(/\s+/g, '') + '-Regular';
  for (const [id, text] of [[1, family], [3, `${ps};landing-subset`], [4, `${family} Regular`], [6, ps]]) {
    records.push({ platform: 3, encoding: 1, language: 0x409, id, bytes: utf16(text) });
  }
  records.sort((a, b) => a.platform - b.platform || a.encoding - b.encoding || a.language - b.language || a.id - b.id);
  const head = Buffer.alloc(6 + records.length * 12);
  head.writeUInt16BE(0, 0); head.writeUInt16BE(records.length, 2); head.writeUInt16BE(head.length, 4);
  const strings = [];
  let at = 0;
  records.forEach((r, i) => {
    const o = 6 + i * 12;
    [r.platform, r.encoding, r.language, r.id, r.bytes.length, at].forEach((v, k) => head.writeUInt16BE(v, o + k * 2));
    strings.push(r.bytes);
    at += r.bytes.length;
  });
  return Buffer.concat([head, ...strings]);
}

/** Rebuilds an sfnt with its 'name' table replaced (table checksums and head.checkSumAdjustment recomputed). */
function rename(font, family) {
  const numTables = u16(font, 4);
  const tables = [];
  for (let i = 0; i < numTables; i++) {
    const o = 12 + i * 16;
    const tag = font.toString('latin1', o, o + 4);
    const off = u32(font, o + 8), len = u32(font, o + 12);
    tables.push({ tag, data: Buffer.from(font.subarray(off, off + len)) });
  }
  const name = tables.find((t) => t.tag === 'name');
  if (!name) throw new Error('font has no name table');
  name.data = nameTable(name.data, family);
  tables.sort((a, b) => (a.tag < b.tag ? -1 : 1));
  const headTable = tables.find((t) => t.tag === 'head');
  headTable.data.writeUInt32BE(0, 8);                       // checkSumAdjustment, set below
  const dir = Buffer.alloc(12 + numTables * 16);
  font.copy(dir, 0, 0, 4);                                  // sfnt version
  const es = Math.floor(Math.log2(numTables));
  dir.writeUInt16BE(numTables, 4);
  dir.writeUInt16BE(2 ** es * 16, 6);
  dir.writeUInt16BE(es, 8);
  dir.writeUInt16BE(numTables * 16 - 2 ** es * 16, 10);
  let offset = dir.length;
  const body = [];
  tables.forEach((t, i) => {
    const o = 12 + i * 16;
    dir.write(t.tag, o, 4, 'latin1');
    dir.writeUInt32BE(checksum(t.data), o + 4);
    dir.writeUInt32BE(offset, o + 8);
    dir.writeUInt32BE(t.data.length, o + 12);
    const padded = Buffer.concat([t.data, Buffer.alloc(pad4(t.data.length) - t.data.length)]);
    body.push(padded);
    offset += padded.length;
  });
  const out = Buffer.concat([dir, ...body]);
  const headOffset = u32(dir, 12 + tables.indexOf(headTable) * 16 + 8);
  out.writeUInt32BE((0xb1b0afba - checksum(out)) >>> 0, headOffset + 8);
  return out;
}

// ------------------------------------------------------------------ run
const all = collectText();
fs.mkdirSync(OUT, { recursive: true });
const coverage = {};
for (const face of FACES) {
  const src = path.join(SRC, face.file);
  if (!fs.existsSync(src)) throw new Error(`Missing ${src} (set FONT_SRC to the folder with the project's TTF files)`);
  const text = [...new Set(face.text(all))].sort().join('');
  const sfnt = await subsetFont(fs.readFileSync(src), text, { targetFormat: 'sfnt', preserveNameIds: [13, 14] });
  const woff2 = await fontverter.convert(rename(Buffer.from(sfnt), face.family), 'woff2', 'sfnt');
  fs.writeFileSync(path.join(OUT, face.out), woff2);
  coverage[face.out] = text;
  console.log(`${face.out.padEnd(14)} ${String([...text].length).padStart(5)} characters  ${(woff2.length / 1024).toFixed(1).padStart(7)} KB`);
}
fs.writeFileSync(path.join(OUT, 'coverage.json'), JSON.stringify(coverage));
