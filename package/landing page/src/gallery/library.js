// The sample gallery every product view on the page shows: groups, their files, what a tagger would say about each
// picture, the ComfyUI parameters of a render, and the colour groups a user might sort them into.
// Everything is generated from seeds, so it is the same on every visit and costs nothing to download.
import { artwork, figureTags, paletteTone } from './art.js';
import { seeded } from './random.js';

export const SWATCH = {
  rose: '#d4878a', coral: '#dd9474', amber: '#d9a54e', sand: '#c4ad7c', moss: '#8eab73', sage: '#86a48f',
  teal: '#5f9e9a', sky: '#78a6cf', cobalt: '#6c88c8', lavender: '#9a8ac6', plum: '#b07aa6', slate: '#8893a5',
};

const D = {
  sdxlP: [832, 1216], sdxlT: [768, 1344], sdxlS: [1024, 1024], sdxlL: [1216, 832], sdxlW: [1344, 768],
  p34: [1800, 2400], p43: [2400, 1800], sq: [3000, 3000], uhd: [3840, 2160], fhd: [1920, 1080], uw: [5120, 2160], p23: [1600, 2400],
  av: [1024, 1024],
};

/**
 * kind decides file names and whether a render carries ComfyUI parameters; count is what the home page says
 * (the page only ever generates `n` of them).
 */
export const GROUPS = [
  { key: 'starry', kind: 'comfy', family: 'animagine', count: 342, n: 30, styles: ['moonlit', 'town', 'aurora', 'bokeh', 'portrait', 'moonlit'],
    palettes: ['night', 'deep', 'lavender', 'lagoon', 'amber', 'slate'], dims: [D.sdxlP, D.sdxlL, D.sdxlW, D.sdxlS], cover: ['moonlit', 'night', 1344, 768], days: 1 },
  { key: 'chara', kind: 'comfy', family: 'sdxl', count: 256, n: 30, styles: ['portrait'], palettes: ['lavender', 'sakura', 'slate', 'amber', 'mint', 'peach'],
    dims: [D.sdxlP, D.sdxlT], cover: ['portrait', 'sakura', 768, 1344], days: 2 },
  { key: 'land', kind: 'pixiv', count: 486, n: 30, styles: ['hills', 'sea', 'waves', 'botanic', 'pixel', 'aurora', 'hills'],
    palettes: ['dawn', 'mint', 'lagoon', 'sage', 'peach', 'forest', 'slate', 'dusk'], dims: [D.uhd, D.fhd, D.p43, D.uw], cover: ['hills', 'dawn', 5120, 2160], days: 3 },
  { key: 'cats', kind: 'pixiv', count: 59, n: 14, styles: ['cat'], palettes: ['dawn', 'lavender', 'amber', 'peach', 'dusk', 'lagoon', 'sage'],
    dims: [D.p34, D.sq, D.p43], cover: ['cat', 'peach', 3000, 3000], days: 12 },
  { key: 'flora', kind: 'mixed', count: 88, n: 14, styles: ['botanic', 'stilllife', 'botanic'], palettes: ['sakura', 'sage', 'mint', 'lavender', 'dawn', 'forest'],
    dims: [D.p34, D.sq, D.p43], cover: ['stilllife', 'sage', 1800, 2400], days: 20 },
  { key: 'street', kind: 'pixiv', count: 152, n: 14, styles: ['town', 'bokeh', 'pixel', 'town'], palettes: ['amber', 'night', 'deep', 'dusk', 'slate'],
    dims: [D.uhd, D.p43, D.fhd, D.p34], cover: ['town', 'amber', 2400, 1800], days: 15 },
  { key: 'seaside', kind: 'mixed', count: 71, n: 12, styles: ['sea', 'waves', 'portrait', 'sea'], palettes: ['lagoon', 'peach', 'mint', 'dawn', 'deep'],
    dims: [D.uhd, D.p43, D.p34], cover: ['sea', 'lagoon', 2048, 1365], days: 25 },
  { key: 'pixel', kind: 'pixiv', count: 48, n: 10, styles: ['pixel'], palettes: ['lagoon', 'forest', 'mint', 'sakura', 'deep', 'dusk'],
    dims: [D.p43, D.sq, D.p34], cover: ['pixel', 'dusk', 2400, 1350], days: 70 },
  { key: 'colors', kind: 'pixiv', count: 52, n: 10, styles: ['bauhaus', 'waves', 'hills'], palettes: ['amber', 'dusk', 'lagoon', 'sage', 'peach', 'forest'],
    dims: [D.sq, D.p43], cover: ['bauhaus', 'amber', 2560, 1440], days: 50 },
  { key: 'wall', kind: 'mixed', count: 94, n: 10, styles: ['sea', 'hills', 'aurora', 'moonlit', 'town'], palettes: ['lagoon', 'deep', 'night', 'dawn', 'mint', 'dusk'],
    dims: [D.uhd, D.uw], cover: ['aurora', 'deep', 3840, 2160], days: 9 },
  { key: 'avatar', kind: 'mixed', count: 46, n: 10, styles: ['portrait', 'cat', 'portrait'], palettes: ['sakura', 'lagoon', 'amber', 'lavender', 'mint'],
    dims: [D.av], cover: ['portrait', 'lagoon', 1024, 1024], days: 30 },
  { key: 'inbox', kind: 'mixed', count: 213, n: 12, styles: ['hills', 'moonlit', 'sea', 'botanic', 'town', 'portrait', 'cat', 'bokeh', 'stilllife'],
    palettes: ['dusk', 'dawn', 'mint', 'lagoon', 'lavender', 'sakura', 'amber', 'night', 'peach'], dims: [D.fhd, D.sdxlP, D.p34, D.sq], cover: ['bokeh', 'dusk', 1080, 1920], days: 0 },
];
export const GROUP = Object.fromEntries(GROUPS.map((g) => [g.key, g]));

// ------------------------------------------------------------------ what a tagger would say (booru style)
const STYLE_TAGS = {
  hills: { always: ['scenery', 'outdoors', 'no_humans', 'sky'], some: ['mountain', 'landscape', 'hill', 'horizon', 'gradient_sky', 'sun', 'cloud', 'bird', 'field', 'sunset', 'sunrise', 'evening'] },
  moonlit: { always: ['night', 'night_sky', 'starry_sky', 'moon', 'scenery', 'outdoors'], some: ['full_moon', 'hill', 'silhouette', 'sitting', 'cat', 'from_behind', 'grass', 'wide_shot', 'moonlight'] },
  sea: { always: ['ocean', 'horizon', 'scenery', 'outdoors', 'water'], some: ['sky', 'sun', 'sunset', 'reflection', 'island', 'waves', 'no_humans', 'beach', 'cloud', 'sunlight', 'summer'] },
  botanic: { always: ['flower', 'plant', 'no_humans'], some: ['leaf', 'still_life', 'simple_background', 'pink_flower', 'yellow_flower', 'stem', 'botanical', 'flat_color', 'blooming'] },
  bauhaus: { always: ['abstract', 'geometric_pattern', 'no_humans'], some: ['pattern', 'colorful', 'flat_color', 'circle', 'triangle', 'square', 'tile', 'minimalism', 'shape'] },
  waves: { always: ['wave', 'pattern', 'no_humans'], some: ['ocean', 'seigaiha', 'water', 'sun', 'traditional_media', 'ukiyo-e', 'sky', 'japanese_style'] },
  town: { always: ['night', 'city', 'building', 'no_humans', 'scenery'], some: ['cityscape', 'window', 'city_lights', 'crescent_moon', 'starry_sky', 'skyline', 'rooftop', 'light'] },
  portrait: { always: ['1girl', 'solo', 'upper_body', 'school_uniform', 'serafuku', 'sailor_collar'], some: ['smile', 'blush', 'bangs', 'neck_ribbon', 'petals', 'cherry_blossoms', 'closed_mouth', 'light_smile', 'backlighting', 'light_particles', 'depth_of_field', 'wind', 'floating_hair'] },
  cat: { always: ['cat', 'no_humans', 'animal_focus'], some: ['indoors', 'window', 'sunlight', 'sitting', 'tail', 'whiskers', 'animal', 'looking_at_viewer', 'full_body', 'shadow'] },
  aurora: { always: ['aurora', 'night_sky', 'starry_sky', 'scenery', 'no_humans'], some: ['snow', 'mountain', 'winter', 'landscape', 'outdoors', 'night', 'cold'] },
  bokeh: { always: ['bokeh', 'depth_of_field', 'no_humans'], some: ['blurry', 'light_particles', 'abstract', 'lens_flare', 'night', 'city_lights', 'glowing', 'light'] },
  pixel: { always: ['pixel_art', 'scenery', 'no_humans'], some: ['tree', 'pine_tree', 'mountain', 'cloud', 'sun', 'outdoors', 'landscape', 'forest', 'retro_artstyle', 'sky'] },
  stilllife: { always: ['still_life', 'no_humans', 'indoors'], some: ['flower', 'vase', 'cup', 'saucer', 'table', 'sunlight', 'fruit', 'window_shadow', 'teacup', 'shadow'] },
};
const PALETTE_TAGS = {
  dusk: ['sunset', 'purple_theme'], dawn: ['pastel_colors', 'orange_theme'], mint: ['green_theme', 'pastel_colors'],
  lagoon: ['blue_theme', 'aqua_theme'], lavender: ['purple_theme', 'pastel_colors'], sakura: ['pink_theme', 'pastel_colors'],
  forest: ['green_theme', 'nature'], amber: ['orange_theme', 'warm_colors'], night: ['blue_theme', 'dark'], slate: ['grey_theme', 'muted_color'],
  peach: ['orange_theme', 'pastel_colors'], sage: ['green_theme', 'muted_color'], deep: ['blue_theme', 'dark'],
};

// ------------------------------------------------------------------ ComfyUI
const MODELS = {
  animagine: ['animagine-xl-4.0.safetensors', 'animagine-xl-4.0-opt.safetensors'],
  sdxl: ['sd_xl_base_1.0.safetensors', 'juggernautXL_v9.safetensors', 'dreamshaperXL_v21.safetensors'],
};
const SAMPLERS = ['euler', 'euler_ancestral', 'dpmpp_2m', 'dpmpp_2m_sde', 'dpmpp_3m_sde', 'uni_pc'];
const SCHEDULERS = ['normal', 'karras', 'exponential', 'simple', 'sgm_uniform'];
const QUALITY = ['masterpiece', 'best quality', 'amazing quality', 'very aesthetic', 'absurdres', 'highres'];
const PHRASES = ['detailed background', 'soft lighting', 'cinematic lighting', 'beautiful detailed sky', 'depth of field', 'volumetric lighting', 'pastel colors', 'film grain', 'atmospheric', 'serene'];
const NEGATIVE = ['lowres', 'bad anatomy', 'bad hands', 'text', 'error', 'missing fingers', 'extra digits', 'cropped', 'worst quality', 'low quality', 'jpeg artifacts', 'signature', 'watermark', 'blurry'];

/** Which tags a user added by hand, and to how many files: index into data.userTags. */
const USER_TAG_RATE = 0.2;

const cache = new Map();

/**
 * The files of a group: { id, group, i, style, palette, w, h, name, ext, bytes, tags: [{ tag, score }], user: [index],
 * note (index | null), comfy | null, tone: [r, g, b], created (days ago) }.
 */
export function filesOf(key) {
  if (cache.has(key)) return cache.get(key);
  const g = GROUP[key];
  const r = seeded(`landing|${key}`);
  const list = [];
  for (let i = 0; i < g.n; i++) {
    const style = g.styles[i % g.styles.length], palette = r.pick(g.palettes);
    const [w, h] = r.pick(g.dims);
    const seed = `${key}-${i}`;
    const T = STYLE_TAGS[style];
    const picked = r.shuffle(T.some).slice(0, r.int(3, 6));
    const names = [...new Set([...T.always, ...figureTags(seed, style, palette, w, h), ...picked, ...PALETTE_TAGS[palette]])];
    const tags = names.map((tag, k) => ({ tag, score: Math.max(0.36, Math.min(0.99, (k < T.always.length ? 0.93 : 0.82) - k * 0.018 + r.range(-0.05, 0.05))) }))
      .sort((a, b) => b.score - a.score);
    const user = r.chance(USER_TAG_RATE) ? [r.int(0, 5)] : [];
    if (key === 'chara' && i % 5 === 2 && !user.includes(2)) user.push(2);   // "to retouch": the assistant's errand
    const comfy = g.kind === 'comfy' ? {
      model: r.pick(MODELS[g.family]),
      seed: String(r.int(100000000, 999999999)) + String(r.int(10, 99)),
      sampler: r.pick(SAMPLERS), scheduler: r.pick(SCHEDULERS),
      steps: r.int(20, 36), cfg: (r.int(8, 16) / 2).toFixed(1), denoise: '1.0',
      positive: [...r.shuffle(QUALITY).slice(0, 3), ...names.slice(0, 7).filter((t) => t !== 'no_humans').map((t) => t.replace(/_/g, ' ')), ...r.shuffle(PHRASES).slice(0, 2)].join(', '),
      negative: r.shuffle(NEGATIVE).slice(0, 7).join(', '),
    } : null;
    const ext = g.kind === 'comfy' ? 'png' : r.chance(0.7) ? 'jpg' : 'png';
    const name = g.kind === 'comfy' ? `ComfyUI_${String(400 + i * 7).padStart(5, '0')}_` : g.kind === 'pixiv' ? `${r.int(100000000, 129999999)}_p0` : `IMG_${r.int(1000, 9999)}`;
    const bytes = Math.round(w * h * (ext === 'png' ? r.range(1.2, 1.9) : r.range(0.35, 0.7)));
    list.push({
      id: `${key}-${i}`, group: key, i, style, palette, w, h, name, ext, bytes, tags, user,
      note: r.chance(0.25) ? r.int(0, 2) : null, comfy, tone: paletteTone(palette),
      created: g.days + i * 0.35 + r.range(0, 0.3),
    });
  }
  cache.set(key, list);
  return list;
}

/** A picture's address (an SVG data URI, drawn once and kept). */
export const srcOf = (f) => artwork(`${f.group}-${f.i}`, f.style, f.palette, f.w, f.h);
/** A group's cover. */
export const coverOf = (g) => artwork(`cover-${g.key}`, g.cover[0], g.cover[1], g.cover[2], g.cover[3]);
export const coverRatio = (g) => g.cover[2] / g.cover[3];

/** Every generated file of every group (the search corpus). */
export const allFiles = () => GROUPS.flatMap((g) => filesOf(g.key));

// ------------------------------------------------------------------ colour groups
/**
 * Two configurations for "Starry nights": by tone (from the picture's palette) and by rating (picked at random,
 * a few left outside every colour group). Names are keys into data.tone / data.rating.
 */
export const CONFIGS = {
  tone: {
    groups: [
      { id: 'cold', color: SWATCH.cobalt, palettes: ['night', 'deep', 'lagoon'] },
      { id: 'warm', color: SWATCH.amber, palettes: ['amber'] },
      { id: 'violet', color: SWATCH.lavender, palettes: ['lavender'] },
      { id: 'ink', color: SWATCH.slate, palettes: ['slate'] },
    ],
    of: (f) => ({ night: 'cold', deep: 'cold', lagoon: 'cold', amber: 'warm', lavender: 'violet', slate: 'ink' })[f.palette] ?? null,
  },
  rating: {
    groups: [
      { id: 'picks', color: SWATCH.amber },
      { id: 'keep', color: SWATCH.moss },
      { id: 'maybe', color: SWATCH.sand },
      { id: 'later', color: SWATCH.rose },
    ],
    of: (f) => {
      const r = seeded(`rating|${f.id}`)();
      return r < 0.16 ? 'picks' : r < 0.55 ? 'keep' : r < 0.8 ? 'maybe' : r < 0.92 ? 'later' : null;
    },
  },
};

/** File sizes the way the app writes them. */
export function formatBytes(n, zh = false) {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let u = 0, v = n;
  while (v >= 1024 && u < units.length - 1) { v /= 1024; u++; }
  const s = v >= 100 || u === 0 ? Math.round(v).toString() : v.toFixed(1);
  return zh ? `${s} ${units[u]}` : `${s} ${units[u]}`;
}
