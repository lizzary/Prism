// Run before every build: every Chinese character the page writes must be in the shipped subset, or it would fall
// back to a system font. Needs no source fonts — it reads the coverage list that `npm run fonts` writes.
import fs from 'node:fs';
import path from 'node:path';
import { collectText, isCjk, ZH_PUNCT, ROOT } from './text.mjs';

const file = path.join(ROOT, 'src/assets/fonts/coverage.json');
if (!fs.existsSync(file)) {
  console.error('No font subsets yet: run `npm run fonts`.');
  process.exit(1);
}
const covered = new Set(JSON.parse(fs.readFileSync(file, 'utf8'))['rounded.woff2']);
const missing = [...collectText()].filter((ch) => (isCjk(ch) || ZH_PUNCT.includes(ch)) && !covered.has(ch));
if (missing.length) {
  console.error(`The Chinese font subset is missing ${missing.length} character(s): ${missing.join('')}\nRun \`npm run fonts\` and commit src/assets/fonts.`);
  process.exit(1);
}
console.log('Font subsets cover every character on the page.');
