import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const desktopDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(desktopDir, '..');
const binDir = path.join(repoRoot, 'bin');
const releaseDir = path.join(desktopDir, 'release');

function run(cmd, args, cwd = desktopDir, env = process.env) {
  console.log(`\n$ ${cmd} ${args.join(' ')}`);
  execFileSync(cmd, args, { cwd, stdio: 'inherit', env });
}

function dirSizeBytes(target) {
  if (!fs.existsSync(target)) return 0;
  const st = fs.lstatSync(target);
  if (st.isSymbolicLink()) return 0;
  if (!st.isDirectory()) return st.size;
  let total = 0;
  for (const name of fs.readdirSync(target)) {
    total += dirSizeBytes(path.join(target, name));
  }
  return total;
}

function fmtMB(bytes) {
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}

// 1. Build stripped pure-Go sidecar (CGO_ENABLED=0, zero MyGo)
fs.mkdirSync(binDir, { recursive: true });
const sidecarPath = path.join(binDir, 'mote-sidecar');
const version = process.env.VERSION || '0.1.0-electron';
const commit = execFileSync('git', ['rev-parse', '--short', 'HEAD'], { cwd: repoRoot }).toString().trim();
run(
  'go',
  [
    'build',
    '-trimpath',
    `-ldflags=-s -w -X main.version=${version} -X main.commit=${commit}`,
    '-o',
    sidecarPath,
    './cmd/mote-sidecar',
  ],
  repoRoot,
  { ...process.env, CGO_ENABLED: '0' },
);

// 2. Build Vite frontend + single-file esbuild Electron main/preload
run('pnpm', ['run', 'build']);

// 3. Package macOS arm64 .app via electron-builder (directory output -> extreme afterPack -> ULMO LZMA .dmg)
fs.rmSync(releaseDir, { recursive: true, force: true });
run('pnpm', ['exec', 'electron-builder', '--mac', 'dir', '--arm64', '--config', 'electron-builder.yml']);

const appPath = path.join(releaseDir, 'mac-arm64', 'Mote.app');
if (!fs.existsSync(appPath)) {
  throw new Error(`Expected packaged app at ${appPath}`);
}

// Re-sign ad-hoc after Fuse flipping so macOS arm64 executes cleanly without code signature violation
run('codesign', ['--force', '--deep', '--sign', '-', appPath], desktopDir);

// 4. Create ultra-compressed ULMO (LZMA) DMG
const dmgStage = path.join(releaseDir, 'dmg-stage');
fs.rmSync(dmgStage, { recursive: true, force: true });
fs.mkdirSync(dmgStage, { recursive: true });
execFileSync('cp', ['-a', appPath, path.join(dmgStage, 'Mote.app')]);
fs.symlinkSync('/Applications', path.join(dmgStage, 'Applications'));

const dmgPath = path.join(releaseDir, `Mote-${version}-darwin-arm64.dmg`);
if (fs.existsSync(dmgPath)) fs.unlinkSync(dmgPath);
run('hdiutil', [
  'create',
  '-volname',
  'Mote',
  '-srcfolder',
  dmgStage,
  '-ov',
  '-format',
  'ULMO', // LZMA maximum compression on macOS
  dmgPath,
]);
fs.rmSync(dmgStage, { recursive: true, force: true });

// 5. Print full size breakdown
const asarSize = dirSizeBytes(path.join(appPath, 'Contents', 'Resources', 'app.asar'));
const sidecarSize = dirSizeBytes(path.join(appPath, 'Contents', 'Resources', 'bin', 'mote-sidecar'));
const appSize = dirSizeBytes(appPath);
const dmgSize = dirSizeBytes(dmgPath);
const frameworkSize = dirSizeBytes(path.join(appPath, 'Contents', 'Frameworks'));

console.log('\n================ Mote Electron + Go Sidecar Size Report ================');
console.log(`  app.asar (frontend + main): ${fmtMB(asarSize)}`);
console.log(`  Go sidecar (mote-sidecar):  ${fmtMB(sidecarSize)}`);
console.log(`  Electron Frameworks:        ${fmtMB(frameworkSize)}`);
console.log(`  Unpacked Mote.app total:    ${fmtMB(appSize)}`);
console.log(`  Compressed ULMO .dmg:       ${fmtMB(dmgSize)}`);
console.log('========================================================================\n');
