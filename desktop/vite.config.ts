import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

/**
 * Strips legacy .ttf and .woff fonts (e.g. from KaTeX) from the production bundle.
 * Electron ships modern Chromium with 100% native .woff2 support — removing .ttf and .woff
 * saves ~1.8 MB from app.asar with zero visual loss.
 */
function stripLegacyFonts(): Plugin {
  return {
    name: 'mote-strip-legacy-fonts',
    generateBundle(_options, bundle) {
      for (const fileName of Object.keys(bundle)) {
        if (/\.(ttf|woff|eot)$/i.test(fileName)) {
          delete bundle[fileName];
        }
      }
      // Clean @font-face declarations pointing to stripped .woff/.ttf fallbacks
      for (const item of Object.values(bundle)) {
        if (item.type === 'asset' && item.fileName.endsWith('.css') && typeof item.source === 'string') {
          item.source = item.source.replace(
            /,url\([^)]+\.(?:woff|ttf)\)\s*format\([^)]+\)/gi,
            '',
          );
        }
      }
    },
  };
}

export default defineConfig({
  base: './',
  plugins: [react(), tailwindcss(), stripLegacyFonts()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'chrome134',
    minify: 'esbuild',
    sourcemap: false,
    cssCodeSplit: true,
    assetsInlineLimit: 4096,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('node_modules/katex')) {
            return 'katex-lazy';
          }
          if (id.includes('node_modules/lowlight') || id.includes('node_modules/highlight.js')) {
            return 'syntax-highlight';
          }
          if (id.includes('node_modules/@tiptap') || id.includes('node_modules/prosemirror')) {
            return 'editor-core';
          }
          if (id.includes('node_modules/react') || id.includes('node_modules/scheduler')) {
            return 'react-vendor';
          }
          if (id.includes('node_modules/lucide-react')) {
            return 'icons';
          }
          return undefined;
        },
      },
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
  },
});
