// Search over the sample gallery, the way the app searches: every chosen field at once, the results the union.
//   tags        model tags and the user's own (a term matches when the tag contains it; spaces count as "_")
//   positive / negative   the ComfyUI prompts
//   semantic    text to image — here the words of a description are matched against what each picture shows
//               (in the app an image model compares the meaning of the words with the picture itself)
//   similar     image to image — style and colour close to a chosen picture
// Group names match on their own and come back as groups.
import { GROUPS, allFiles } from './library.js';

/** What words of a description mean, in terms of what the generated pictures show. */
const CONCEPTS = [
  [['night', 'nights', 'dark', 'star', 'stars', 'starry', '夜', '夜晚', '星', '星空', '深夜'], { styles: ['moonlit', 'town', 'aurora'], palettes: ['night', 'deep'] }],
  [['moon', 'moonlight', '月', '月亮', '月光'], { styles: ['moonlit'] }],
  [['sea', 'ocean', 'beach', 'water', 'wave', 'waves', 'shore', '海', '大海', '海边', '浪'], { styles: ['sea', 'waves'] }],
  [['cat', 'cats', 'kitten', '猫', '小猫'], { styles: ['cat'] }],
  [['girl', 'character', 'portrait', 'person', 'face', '少女', '女孩', '角色', '人物', '立绘'], { styles: ['portrait'] }],
  [['flower', 'flowers', 'plant', 'bloom', 'vase', '花', '植物', '花瓶'], { styles: ['botanic', 'stilllife'] }],
  [['city', 'town', 'street', 'building', 'buildings', 'lights', '城市', '街', '街景', '灯'], { styles: ['town', 'bokeh'] }],
  [['snow', 'winter', 'aurora', 'cold', 'northern', '雪', '冬', '冬天', '极光'], { styles: ['aurora'], palettes: ['slate'] }],
  [['dusk', 'sunset', 'evening', 'twilight', '黄昏', '傍晚', '日落', '夕阳'], { palettes: ['dusk', 'amber', 'peach'] }],
  [['dawn', 'morning', 'sunrise', '清晨', '早晨', '日出'], { palettes: ['dawn', 'peach'] }],
  [['quiet', 'calm', 'still', 'peaceful', 'soft', '安静', '宁静', '平静', '温柔'], { palettes: ['lagoon', 'sage', 'mint', 'slate', 'dawn'], styles: ['sea', 'hills'] }],
  [['warm', 'gold', 'golden', '暖', '温暖', '金色'], { palettes: ['amber', 'peach', 'dawn'] }],
  [['pink', 'sakura', 'cherry', '粉', '粉色', '樱花'], { palettes: ['sakura'] }],
  [['purple', 'violet', 'lavender', '紫', '紫色'], { palettes: ['lavender', 'dusk'] }],
  [['blue', '蓝', '蓝色'], { palettes: ['lagoon', 'deep', 'night'] }],
  [['green', 'forest', 'nature', '绿', '绿色', '森林'], { palettes: ['forest', 'sage', 'mint'] }],
  [['pixel', 'retro', '像素'], { styles: ['pixel'] }],
  [['abstract', 'geometric', 'shapes', 'pattern', '抽象', '几何', '图案'], { styles: ['bauhaus', 'waves'] }],
  [['bokeh', 'blur', 'blurry', 'glow', '光斑', '虚化'], { styles: ['bokeh'] }],
  [['hill', 'hills', 'mountain', 'mountains', 'landscape', 'field', '山', '山丘', '风景', '原野'], { styles: ['hills', 'pixel'] }],
  [['table', 'cup', 'still life', 'teacup', '静物', '茶杯', '桌'], { styles: ['stilllife'] }],
];

const words = (q) => q.toLowerCase().split(/[\s,，。、;；]+/).filter(Boolean);
const norm = (s) => s.toLowerCase().replace(/\s+/g, '_');

/** How well a description matches a picture: 0 (not at all) … 1. */
function semanticScore(q, f) {
  const ws = words(q);
  // Chinese is written without spaces: look for each concept's words inside the query as well
  const hits = CONCEPTS.filter(([keys]) => keys.some((k) => ws.includes(k) || (/[\u3400-\u9fff]/.test(k) && q.includes(k))));
  if (!hits.length) return 0;
  let s = 0;
  for (const [, c] of hits) {
    if (c.styles?.includes(f.style)) s += 1;
    if (c.palettes?.includes(f.palette)) s += 0.7;
  }
  return Math.min(1, s / (hits.length * 1.1));
}

const tone = (f) => f.tone;
function similarScore(ref, f) {
  if (ref.id === f.id) return 0;
  const [a, b] = [tone(ref), tone(f)];
  const d = Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]) / 441;
  return Math.max(0, (ref.style === f.style ? 0.45 : 0) + 0.55 * (1 - d * 2.2));
}

/**
 * @param q        the query text
 * @param domains  Set of 'tags' | 'positive' | 'negative' | 'semantic' | 'similar'
 * @param ref      the picture to search by (image to image), or null
 * @param names    { groupKey: localized name }, userTags: the user's own tags (localized)
 * @returns { groups: [key], files: [{ f, score, why: [{ domain, text, term, sim }] }] }
 */
export function search(q, domains, { ref = null, names = {}, userTags = [] } = {}) {
  const query = q.trim();
  const terms = query ? query.split(/[,，]/).map((x) => x.trim()).filter(Boolean) : [];
  const out = [];
  const groups = query ? GROUPS.filter((g) => (names[g.key] ?? '').toLowerCase().includes(query.toLowerCase())).map((g) => g.key) : [];
  if (!terms.length && !(domains.has('similar') && ref)) return { groups, files: [] };

  for (const f of allFiles()) {
    const why = [];
    let score = 0;
    if (domains.has('tags')) {
      for (const term of terms) {
        const nt = norm(term);
        const own = f.user.map((k) => userTags[k]).find((u) => u && u.toLowerCase().includes(term.toLowerCase()));
        const tag = f.tags.find((tg) => tg.tag.includes(nt));
        if (own) { why.push({ domain: 'tags', text: own, term }); score += 1.2; } else if (tag) { why.push({ domain: 'tags', text: tag.tag, term: nt }); score += 0.6 + tag.score * 0.6; }
      }
    }
    for (const d of ['positive', 'negative']) {
      if (!domains.has(d) || !f.comfy) continue;
      const text = f.comfy[d];
      for (const term of terms) {
        const i = text.toLowerCase().indexOf(term.toLowerCase());
        if (i >= 0) { why.push({ domain: d, text, term, at: i }); score += 0.9; }
      }
    }
    if (domains.has('semantic') && query) {
      const sc = semanticScore(query, f);
      if (sc > 0.3) { why.push({ domain: 'semantic', sim: sc }); score += sc * 1.4; }
    }
    if (domains.has('similar') && ref) {
      const sc = similarScore(ref, f);
      if (sc > 0.62) { why.push({ domain: 'similar', sim: sc }); score += sc * 1.6; }
    }
    if (why.length) out.push({ f, score, why });
  }
  out.sort((a, b) => b.score - a.score);
  return { groups, files: out };
}
