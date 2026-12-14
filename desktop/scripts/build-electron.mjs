import * as esbuild from 'esbuild';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const root = path.resolve(__dirname, '..');
const outDir = path.join(root, 'dist-electron');

fs.mkdirSync(outDir, { recursive: true });

const shared = {
  bundle: true,
  platform: 'node',
  target: 'node22',
  format: 'cjs',
  minify: true,
  treeShaking: true,
  sourcemap: false,
  external: ['electron'],
  logLevel: 'info',
};

await Promise.all([
  esbuild.build({
    ...shared,
    entryPoints: [path.join(root, 'electron/main.ts')],
    outfile: path.join(outDir, 'main.cjs'),
  }),
  esbuild.build({
    ...shared,
    entryPoints: [path.join(root, 'electron/preload.ts')],
    outfile: path.join(outDir, 'preload.cjs'),
  }),
]);

const mainSize = fs.statSync(path.join(outDir, 'main.cjs')).size;
const preloadSize = fs.statSync(path.join(outDir, 'preload.cjs')).size;
console.log(
  `[build-electron] bundled main.cjs (${(mainSize / 1024).toFixed(1)} KB) + preload.cjs (${(preloadSize / 1024).toFixed(1)} KB) — 0 node_modules shipped`,
);
