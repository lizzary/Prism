import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

/**
 * What the first screen needs before the script has run: the Latin face (the headline is set in it) and the small still
 * of the painting that stands in while the painting is made. Their file names carry a content hash, known only once
 * the bundle is written.
 */
function preloadFirstScreen() {
  return {
    name: 'preload-first-screen',
    apply: 'build',
    transformIndexHtml(html, ctx) {
      const files = Object.keys(ctx.bundle ?? {});
      const font = files.find((f) => /jakarta-[^/]*\.woff2$/.test(f));
      const still = files.find((f) => /starry-still-[^/]*\.webp$/.test(f));
      return [
        font && { tag: 'link', attrs: { rel: 'preload', href: `./${font}`, as: 'font', type: 'font/woff2', crossorigin: '' }, injectTo: 'head' },
        still && { tag: 'link', attrs: { rel: 'preload', href: `./${still}`, as: 'image', type: 'image/webp', fetchpriority: 'high' }, injectTo: 'head' },
      ].filter(Boolean);
    },
  };
}

export default defineConfig({
  plugins: [react(), preloadFirstScreen()],
  // relative asset paths: the built site can be served from any folder or sub-path
  base: './',
  server: { port: 5197 },
  worker: { format: 'es' },
  build: { outDir: 'dist', emptyOutDir: true, assetsInlineLimit: 0 },
});
