import { execFileSync } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const desktopDir = path.resolve(__dirname, '..');
const repoRoot = path.resolve(desktopDir, '..');
const binDir = path.join(repoRoot, 'bin');
const releaseDir = path.join(desktopDir, 'release');

function parseArgs(argv) {
  const opts = {
    arch: process.env.ARCH || 'arm64',
    version: process.env.VERSION || '0.2.0',
    commit: process.env.COMMIT || '',
    outDir: process.env.OUT_DIR || releaseDir,
    skipBuildWeb: false,
  };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--arch' && argv[i + 1]) {
      opts.arch = argv[++i];
    } else if (a.startsWith('--arch=')) {
      opts.arch = a.slice('--arch='.length);
    } else if (a === '--version' && argv[i + 1]) {
      opts.version = argv[++i];
    } else if (a.startsWith('--version=')) {
      opts.version = a.slice('--version='.length);
    } else if (a === '--commit' && argv[i + 1]) {
      opts.commit = argv[++i];
    } else if (a.startsWith('--commit=')) {
      opts.commit = a.slice('--commit='.length);
    } else if (a === '--out-dir' && argv[i + 1]) {
      opts.outDir = path.resolve(process.cwd(), argv[++i]);
    } else if (a.startsWith('--out-dir=')) {
      opts.outDir = path.resolve(process.cwd(), a.slice('--out-dir='.length));
    } else if (a === '--skip-build-web') {
      opts.skipBuildWeb = true;
    }
  }
  return opts;
}

function run(cmd, args, cwd = desktopDir, env = process.env) {
  console.log(`\n$ ${cmd} ${args.join(' ')}`);
  execFileSync(cmd, args, { cwd, stdio: 'inherit', env });
}

function sleepSync(ms) {
  Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);
}

function detachStaleMoteVolumes() {
  try {
    for (const entry of fs.readdirSync('/Volumes')) {
      if (entry === 'Mote' || entry.startsWith('Mote ')) {
        try {
          execFileSync('hdiutil', ['detach', path.join('/Volumes', entry), '-force'], { stdio: 'ignore' });
        } catch {
          // ignore already-detached volume
        }
      }
    }
  } catch {
    // ignore /Volumes read errors
  }
}

function runHdiutilWithRetry(args, { attempts = 5, baseDelayMs = 2000, cleanupPath = '' } = {}) {
  let lastErr;
  for (let attempt = 1; attempt <= attempts; attempt++) {
    try {
      if (cleanupPath && fs.existsSync(cleanupPath)) {
        fs.unlinkSync(cleanupPath);
      }
      run('hdiutil', args);
      return;
    } catch (err) {
      lastErr = err;
      if (attempt === attempts) break;
      const delayMs = baseDelayMs * Math.pow(2, attempt - 1);
      console.warn(
        `[package-macos] hdiutil attempt ${attempt}/${attempts} failed (transient macOS diskimages-helper/Spotlight race); detaching stale volumes and retrying in ${delayMs}ms...`,
      );
      detachStaleMoteVolumes();
      sleepSync(delayMs);
    }
  }
  throw lastErr;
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

function sha256File(filePath) {
  const hash = crypto.createHash('sha256');
  hash.update(fs.readFileSync(filePath));
  return hash.digest('hex');
}

const opts = parseArgs(process.argv.slice(2));
const arch = opts.arch === 'x64' ? 'amd64' : opts.arch;
if (arch !== 'arm64' && arch !== 'amd64') {
  throw new Error(`Unsupported macOS arch "${opts.arch}" (expected arm64 or amd64)`);
}
const ebArchFlag = arch === 'arm64' ? '--arm64' : '--x64';
const ebMacSubdir = arch === 'arm64' ? 'mac-arm64' : 'mac';
const version = opts.version;
const cleanVersion = version.replace(/^v/i, '').split('-')[0] || '0.2.0';
const commit =
  opts.commit ||
  execFileSync('git', ['rev-parse', '--short', 'HEAD'], { cwd: repoRoot }).toString().trim();

// 1. Build stripped pure-Go sidecar for target darwin/<arch> (CGO_ENABLED=0)
fs.rmSync(binDir, { recursive: true, force: true });
fs.mkdirSync(binDir, { recursive: true });
const sidecarPath = path.join(binDir, 'mote-sidecar');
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
  { ...process.env, CGO_ENABLED: '0', GOOS: 'darwin', GOARCH: arch },
);

// 2. Build Vite frontend + single-file esbuild Electron main/preload
if (!opts.skipBuildWeb) {
  run('pnpm', ['run', 'build']);
}

// 3. Package macOS .app via electron-builder (directory output -> extreme afterPack -> ULMO LZMA .dmg)
fs.rmSync(releaseDir, { recursive: true, force: true });
run('pnpm', [
  'exec',
  'electron-builder',
  '--mac',
  'dir',
  ebArchFlag,
  '--publish',
  'never',
  '--config',
  'electron-builder.yml',
  `-c.extraMetadata.version=${cleanVersion}`,
]);

const builtAppPath = path.join(releaseDir, ebMacSubdir, 'Mote.app');
if (!fs.existsSync(builtAppPath)) {
  throw new Error(`Expected packaged app at ${builtAppPath}`);
}

// 4. Sign app bundle (Developer ID if configured, otherwise ad-hoc after Fuse flipping)
const signingIdentity = (process.env.APPLE_SIGNING_IDENTITY || '').trim();
if (signingIdentity) {
  run('codesign', ['--force', '--deep', '--options', 'runtime', '--timestamp', '--sign', signingIdentity, builtAppPath], desktopDir);
} else {
  run('codesign', ['--force', '--deep', '--sign', '-', builtAppPath], desktopDir);
}

// 5. Create ultra-compressed ULMO (LZMA) DMG
fs.mkdirSync(opts.outDir, { recursive: true });
const dmgName = `Mote-${version}-darwin-${arch}.dmg`;
const dmgPath = path.join(opts.outDir, dmgName);
const dmgStage = path.join(releaseDir, `dmg-stage-${arch}`);
fs.rmSync(dmgStage, { recursive: true, force: true });
fs.mkdirSync(dmgStage, { recursive: true });
execFileSync('cp', ['-a', builtAppPath, path.join(dmgStage, 'Mote.app')]);
fs.symlinkSync('/Applications', path.join(dmgStage, 'Applications'));

runHdiutilWithRetry(
  [
    'create',
    '-volname',
    'Mote',
    '-srcfolder',
    dmgStage,
    '-ov',
    '-format',
    'ULMO', // LZMA maximum compression on macOS
    dmgPath,
  ],
  { attempts: 5, baseDelayMs: 2000, cleanupPath: dmgPath },
);
fs.rmSync(dmgStage, { recursive: true, force: true });

// Optional Apple notarization if all credentials are set
const appleId = (process.env.APPLE_ID || '').trim();
const appleTeamId = (process.env.APPLE_TEAM_ID || '').trim();
const appleAppPass = (process.env.APPLE_APP_SPECIFIC_PASSWORD || '').trim();
if (signingIdentity && appleId && appleTeamId && appleAppPass) {
  run('codesign', ['--force', '--timestamp', '--sign', signingIdentity, dmgPath], desktopDir);
  run(
    'xcrun',
    [
      'notarytool',
      'submit',
      dmgPath,
      '--apple-id',
      appleId,
      '--team-id',
      appleTeamId,
      '--password',
      appleAppPass,
      '--wait',
    ],
    desktopDir,
  );
  run('xcrun', ['stapler', 'staple', dmgPath], desktopDir);
}

// Mirror Mote.app into outDir/Mote.app when outDir differs from releaseDir (for CI validation)
const outAppPath = path.join(opts.outDir, 'Mote.app');
if (path.resolve(opts.outDir) !== path.resolve(releaseDir)) {
  fs.rmSync(outAppPath, { recursive: true, force: true });
  execFileSync('cp', ['-a', builtAppPath, outAppPath]);
}

// Write per-arch checksum file
const sumsPath = path.join(opts.outDir, `SHA256SUMS-darwin-${arch}.txt`);
const dmgSha = sha256File(dmgPath);
fs.writeFileSync(sumsPath, `${dmgSha}  ${dmgName}\n`);

// 6. Print full size breakdown
const asarSize = dirSizeBytes(path.join(builtAppPath, 'Contents', 'Resources', 'app.asar'));
const sidecarSize = dirSizeBytes(path.join(builtAppPath, 'Contents', 'Resources', 'bin', 'mote-sidecar'));
const appSize = dirSizeBytes(builtAppPath);
const dmgSize = dirSizeBytes(dmgPath);
const frameworkSize = dirSizeBytes(path.join(builtAppPath, 'Contents', 'Frameworks'));

console.log(`\n================ Mote Electron + Go Sidecar Size Report (${arch}) ================`);
console.log(`  Version / Commit:           ${version} (${commit})`);
console.log(`  app.asar (frontend + main): ${fmtMB(asarSize)}`);
console.log(`  Go sidecar (mote-sidecar):  ${fmtMB(sidecarSize)}`);
console.log(`  Electron Frameworks:        ${fmtMB(frameworkSize)}`);
console.log(`  Unpacked Mote.app total:    ${fmtMB(appSize)}`);
console.log(`  Compressed ULMO .dmg:       ${fmtMB(dmgSize)}`);
console.log(`  SHA-256:                    ${dmgSha}`);
console.log('==================================================================================\n');
