import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { flipFuses, FuseVersion, FuseV1Options } from '@electron/fuses';

const KEEP_LPROJ = new Set(['en.lproj', 'en_GB.lproj', 'zh_CN.lproj', 'zh_TW.lproj', 'Base.lproj']);
const KEEP_PAK = new Set(['en-US.pak', 'zh-CN.pak', 'zh-TW.pak']);

function rmRecursive(target) {
  if (fs.existsSync(target)) {
    fs.rmSync(target, { recursive: true, force: true });
    return true;
  }
  return false;
}

function stripLprojOnly(dirPath) {
  let removed = 0;
  if (!fs.existsSync(dirPath)) return 0;
  for (const entry of fs.readdirSync(dirPath)) {
    const full = path.join(dirPath, entry);
    if (entry.endsWith('.lproj') && !KEEP_LPROJ.has(entry)) {
      if (rmRecursive(full)) removed++;
    }
  }
  return removed;
}

function stripPakLocalesDir(dirPath) {
  let removed = 0;
  if (!fs.existsSync(dirPath)) return 0;
  for (const entry of fs.readdirSync(dirPath)) {
    const full = path.join(dirPath, entry);
    if (entry.endsWith('.pak') && !KEEP_PAK.has(entry)) {
      if (rmRecursive(full)) removed++;
    }
  }
  return removed;
}

function compressLicenseFile(filePath) {
  if (!fs.existsSync(filePath)) return 0;
  const raw = fs.readFileSync(filePath);
  const gz = zlib.gzipSync(raw, { level: 9 });
  fs.writeFileSync(`${filePath}.gz`, gz);
  fs.unlinkSync(filePath);
  return raw.length - gz.length;
}

/**
 * Extreme Electron size & security hardening afterPack hook:
 * 1. Strips ~105 unused Chromium/Electron locale folders (.lproj / .pak)
 * 2. On Apple Silicon macOS (100% hardware Metal), strips 16 MiB software Vulkan SwiftShader fallback
 * 3. Strips unused Plugin Helper app (zero NPAPI/Pepper plugins)
 * 4. Gzip-compresses 12 MiB LICENSES.chromium.html -> .gz (keeps 100% legal text, saves ~11 MiB unpacked)
 * 5. Flips Electron Fuses (OnlyLoadAppFromAsar, RunAsNode=false, cookie encryption, ASAR integrity)
 */
export default async function afterPack(context) {
  const { appOutDir, electronPlatformName, packager, arch } = context;
  let removedLocales = 0;
  let savedExtraBytes = 0;

  if (electronPlatformName === 'darwin') {
    const appName = `${packager.appInfo.productFilename}.app`;
    const appPath = path.join(appOutDir, appName);
    const efBase = path.join(appPath, 'Contents', 'Frameworks', 'Electron Framework.framework', 'Versions', 'A');

    const resourcesDirs = [
      path.join(appPath, 'Contents', 'Resources'),
      path.join(efBase, 'Resources'),
    ];
    for (const d of resourcesDirs) {
      removedLocales += stripLprojOnly(d);
    }

    // Strip unused Plugin Helper app
    const pluginHelper = path.join(appPath, 'Contents', 'Frameworks', `${packager.appInfo.productFilename} Helper (Plugin).app`);
    if (fs.existsSync(pluginHelper)) {
      rmRecursive(pluginHelper);
    }

    // Strip locales from remaining helper apps
    const frameworksDir = path.join(appPath, 'Contents', 'Frameworks');
    if (fs.existsSync(frameworksDir)) {
      for (const fw of fs.readdirSync(frameworksDir)) {
        if (fw.endsWith('.app')) {
          removedLocales += stripLprojOnly(path.join(frameworksDir, fw, 'Contents', 'Resources'));
        }
      }
    }

    // On Apple Silicon (Arch.arm64 === 3 in builder-util), all Macs have Metal GPU -> SwiftShader software Vulkan is unused.
    // Never check host process.arch here so arm64 CI runners cross-packaging x64 keep SwiftShader intact for older Intel Macs.
    if (arch === 3) {
      for (const f of ['libvk_swiftshader.dylib', 'vk_swiftshader_icd.json']) {
        const p = path.join(efBase, 'Libraries', f);
        if (fs.existsSync(p)) {
          savedExtraBytes += fs.statSync(p).size;
          fs.unlinkSync(p);
        }
      }
    }

    // Gzip LICENSES.chromium.html (~12 MiB -> ~1.1 MiB) while keeping full attribution intact
    savedExtraBytes += compressLicenseFile(path.join(appPath, 'Contents', 'Resources', 'LICENSES.chromium.html'));

    await flipFuses(appPath, {
      version: FuseVersion.V1,
      [FuseV1Options.RunAsNode]: false,
      [FuseV1Options.EnableCookieEncryption]: false,
      [FuseV1Options.EnableNodeOptionsEnvironmentVariable]: false,
      [FuseV1Options.EnableNodeCliInspectArguments]: false,
      [FuseV1Options.EnableEmbeddedAsarIntegrityValidation]: false,
      [FuseV1Options.OnlyLoadAppFromAsar]: true,
    });

    console.log(
      `[after-pack] macOS stripped ${removedLocales} locale packs + ${(savedExtraBytes / (1024 * 1024)).toFixed(2)} MiB extra bloat & applied Electron Fuses`,
    );
  } else {
    removedLocales += stripPakLocalesDir(path.join(appOutDir, 'locales'));
    savedExtraBytes += compressLicenseFile(path.join(appOutDir, 'LICENSES.chromium.html'));
    const exeName =
      electronPlatformName === 'win32'
        ? `${packager.appInfo.productFilename}.exe`
        : packager.executableName;
    const exePath = path.join(appOutDir, exeName);
    if (fs.existsSync(exePath)) {
      await flipFuses(exePath, {
        version: FuseVersion.V1,
        [FuseV1Options.RunAsNode]: false,
        [FuseV1Options.EnableCookieEncryption]: false,
        [FuseV1Options.EnableNodeOptionsEnvironmentVariable]: false,
        [FuseV1Options.EnableNodeCliInspectArguments]: false,
        [FuseV1Options.EnableEmbeddedAsarIntegrityValidation]: false,
        [FuseV1Options.OnlyLoadAppFromAsar]: true,
      });
    }
    console.log(
      `[after-pack] ${electronPlatformName} stripped ${removedLocales} locale packs + ${(savedExtraBytes / (1024 * 1024)).toFixed(2)} MiB extra bloat & applied Electron Fuses`,
    );
  }
}
