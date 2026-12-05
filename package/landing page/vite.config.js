import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

/**
 * The Latin face is needed for the first paint (the headline is set in it), so the built page preloads it. Its file
 * name carries a content hash, known only once the bundle is written.
 */
function preloadLatinFont() {
  return {
    name: 'preload-latin-font',
    apply: 'build',
    transformIndexHtml(html, ctx) {
      const font = Object.keys(ctx.bundle ?? {}).find((f) => /jakarta-[^/]*\.woff2$/.test(f));
      if (!font) return html;
      return [{ tag: 'link', attrs: { rel: 'preload', href: `./${font}`, as: 'font', type: 'font/woff2', crossorigin: '' }, injectTo: 'head' }];
    },
  };
}

export default defineConfig({
  plugins: [react(), preloadLatinFont()],
  // relative asset paths: the built site can be served from any folder or sub-path
  base: './',
  server: { port: 5197 },
  worker: { format: 'es' },
  build: { outDir: 'dist', emptyOutDir: true, assetsInlineLimit: 0 },
});
