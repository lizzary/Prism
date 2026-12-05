import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

// The source fonts live next to the app (the served copies are in public/fonts); keep Vite's watcher out of them.
const IGNORED = ['**/font/**', '**/.idea/**'];

export default defineConfig({
  plugins: [react()],
  base: './',
  optimizeDeps: { entries: ['index.html'] },
  server: {
    port: 5191,
    watch: { ignored: IGNORED },
    // Preserve the browser's Host/Origin pair for Prism's same-origin write checks.
    proxy: Object.fromEntries(['/api', '/media', '/mcp'].map(prefix => [
      prefix, { target: process.env.PRISM_BACKEND_URL || 'http://127.0.0.1:6170', changeOrigin: false },
    ])),
  },
  worker: { format: 'es' },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 900,
  },
});
