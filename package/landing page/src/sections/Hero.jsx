// The first screen is Prism's own home page painting, live and full-bleed. Scrolling on, the painting draws back
// into the band at the top of the app's window and the home page gathers round it: the landing page's first picture
// turns out to be the product. On narrow screens (and with reduced motion) the window is left out.
import { useLayoutEffect, useRef, useState } from 'react';
import { useT } from '../i18n/index.jsx';
import { StarryNight } from '../art/starry/StarryNight.jsx';
import { C0 } from '../art/starry/composition.js';
import { Button } from '../components/controls.jsx';
import { HomeWindow, VW } from './HomeWindow.jsx';
import { useInView, useMedia, useReducedMotion, useScrollScene, clamp, lerp, span, easeInOut } from '../lib/hooks.js';
import { SITE } from '../site.js';
import still from '../assets/starry-still.webp';
import s from './Hero.module.css';

const PW = 2800, PH = 820;                 // the painting's composition size

/**
 * Where everything sits for a viewport. The painting's box is the window's band (box), drawn there at k1; at the start
 * it is shown scaled up by s0 so that it covers the screen at k0 with the same crop, which is why it is drawn with
 * s0 times the pixels. (A full-screen canvas scaled down would run out of picture at the band's edges.)
 */
function geometry(W, H) {
  const narrow = W < 720;
  const k0 = Math.max(W / PW, H / PH);
  // on a phone, keep the great spiral in the middle rather than the cypress
  const anchor = narrow ? clamp((W * 0.5 - C0.x * k0) / (W - PW * k0), 0, 1) : 0.72;
  const FW = Math.min(W - 2 * clamp(W * 0.045, 24, 72), 1400);
  const FL = (W - FW) / 2;
  const FT = Math.max(88, H * 0.12);
  const z = FW / VW;
  const BH = Math.min(FW * 0.42, (H - FT) * 0.64);
  const k1 = Math.max(FW / PW, BH / PH);
  const s0 = k0 / k1;
  // the box must still reach both edges of the screen when scaled up (a very tall band would not)
  const bw = Math.max(FW, W / s0), bh = Math.max(BH, H / s0);
  const kb = Math.max(bw / PW, bh / PH);
  return { W, H, anchor, k0, ox0: (W - PW * k0) * anchor, FW, FL, FT, z, BH, bw, bh, kb, oxb: (bw - PW * kb) * anchor, s0: k0 / kb };
}

export function Hero() {
  const { t, zh } = useT();
  const track = useRef(null), paint = useRef(null), win = useRef(null), copy = useRef(null);
  const reduce = useReducedMotion();
  const morph = useMedia('(min-width: 900px) and (min-height: 620px)') && !reduce;
  const [geo, setGeo] = useState(() => geometry(innerWidth, innerHeight));
  const [ready, setReady] = useState(false);
  const G = useRef(geo);
  G.current = geo;

  useLayoutEffect(() => {
    const on = () => setGeo(geometry(innerWidth, innerHeight));
    addEventListener('resize', on);
    return () => removeEventListener('resize', on);
  }, []);

  const onScreen = useInView(track);

  useScrollScene(track, (p) => {
    const g = G.current, el = paint.current, w = win.current, c = copy.current;
    if (!el || !c) return;
    const fade = span(p, 0.02, 0.24);
    track.current.style.setProperty('--f', fade.toFixed(4));
    c.style.opacity = String(1 - fade);
    c.style.transform = `translateY(${-fade * 48}px)`;
    c.style.visibility = fade >= 1 ? 'hidden' : '';
    if (!morph || !w) { el.style.transform = ''; el.style.clipPath = ''; return; }
    // the painting: from covering the screen to covering the window's band, cropped the same way all along
    const e = easeInOut(span(p, 0.06, 0.8));
    const k = lerp(g.k0, g.kb, e), sc = k / g.kb;
    const tx = lerp(g.ox0, g.FL + g.oxb, e) - sc * g.oxb, ty = lerp(0, g.FT, e);
    const top = lerp(0, g.FT, e), left = lerp(0, g.FL, e), right = lerp(g.W, g.FL + g.FW, e), bottom = lerp(g.H, g.FT + g.BH, e);
    const r = lerp(0, 12, e) / sc;
    el.style.transform = `translate(${tx}px, ${ty}px) scale(${sc})`;
    el.style.clipPath = `inset(${(top - ty) / sc}px ${g.bw - (right - tx) / sc}px ${g.bh - (bottom - ty) / sc}px ${(left - tx) / sc}px round ${r}px ${r}px 0 0)`;
    // the window gathers round it, part by part
    const wv = span(p, 0.36, 0.86);
    w.style.setProperty('--w', wv.toFixed(4));
    w.style.setProperty('--e', e.toFixed(4));
    w.style.visibility = wv <= 0 ? 'hidden' : '';
    track.current.dataset.settled = e >= 1 ? 'true' : 'false';
  });

  return (
    <section ref={track} id="top" className={s.hero} data-morph={morph || undefined} data-tone="night" data-away={onScreen ? undefined : true}>
      <div className={s.stage}>
        <div className={s.sky} aria-hidden="true" />
        <div ref={paint} className={s.paint} style={morph ? { width: geo.bw, height: geo.bh, right: 'auto', bottom: 'auto' } : undefined}>
          <StarryNight anchor={geo.anchor} still={still} resolution={morph ? geo.s0 : 1} onReady={() => setReady(true)} />
        </div>
        <div className={s.veil} />

        <div ref={copy} className={s.copy}>
          <h1 className={zh ? `${s.title} kai` : s.title}>{t('hero.title')}</h1>
          <p className={s.lead}>{t('hero.lead')}</p>
          <div className={s.actions}>
            <Button as="a" href="#download" variant="onArtPrimary" size="lg" icon="download">{t('hero.cta')}</Button>
            <Button as="a" href="#why" variant="onArt" size="lg" iconRight="arrow-right">{t('hero.tour')}</Button>
          </div>
          <p className={s.meta}>{t('hero.meta', { version: SITE.version })}</p>
        </div>
        <p className={s.hint} data-on={ready || undefined}><i />{t('hero.painting')}</p>

        {morph && (
          <div ref={win} className={s.window} aria-hidden="true"
            style={{ left: geo.FL, top: geo.FT, width: geo.FW, height: geo.H - geo.FT + 48 }}>
            <div className={s.view} style={{ transform: `scale(${geo.z})` }}>
              <HomeWindow band={Math.round(geo.BH / geo.z)} />
            </div>
          </div>
        )}
        <a href="#why" className={s.cue} aria-label={t('hero.tour')}><span /></a>
      </div>
    </section>
  );
}
