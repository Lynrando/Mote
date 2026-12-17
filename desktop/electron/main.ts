import {
  app,
  BrowserWindow,
  dialog,
  globalShortcut,
  ipcMain,
  Menu,
  nativeImage,
  nativeTheme,
  powerMonitor,
  session,
  shell,
  Tray,
} from 'electron';
import { execFileSync, spawn } from 'node:child_process';
import crypto from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { APP_ORIGIN, mountAppStaticProtocol, mountAssetProtocol, registerAppSchemePrivileges } from './protocol';
import { GoSidecar, resolveSidecarBinaryPath } from './sidecar';
import { WindowManager } from './windows';

const appStartEpochMs = Date.now();

// ---------------------------------------------------------------------------
// BALANCED PEAK-FLUIDITY & LOW-OVERHEAD CHROMIUM FLAGS
// Full V8 TurboFan JIT (no --optimize-for-size throttling) + zero background bloat.
// ---------------------------------------------------------------------------
app.commandLine.appendSwitch('js-flags', '--max-old-space-size=384');
app.commandLine.appendSwitch(
  'disable-features',
  [
    'SpareRendererForSitePerProcess',
    'BackForwardCache',
    'HardwareMediaKeyHandling',
    'MediaRouter',
    'Translate',
    'CalculateNativeWinOcclusion',
    'AutofillServerCommunication',
    'CertificateTransparencyComponentUpdater',
    'PreloadMediaEngagementData',
  ].join(','),
);
app.commandLine.appendSwitch('renderer-process-limit', '2');
// Bounded 8 MiB cache allows V8 bytecode codeCache on mote-app:// to persist across restarts without disk bloat.
app.commandLine.appendSwitch('disk-cache-size', '8388608');
app.commandLine.appendSwitch('disable-software-rasterizer');
app.commandLine.appendSwitch('disable-background-networking');
app.commandLine.appendSwitch('disable-component-update');
app.commandLine.appendSwitch('disable-domain-reliability');
app.commandLine.appendSwitch('disable-sync');
app.commandLine.appendSwitch('disable-speech-api');

registerAppSchemePrivileges();

const sidecar = new GoSidecar();
const sessionToken = crypto.randomBytes(32).toString('hex');
const authHeaders = (): Record<string, string> => ({ 'X-Mote-Token': sessionToken });
const CORS_ORIGINS = [APP_ORIGIN, 'http://127.0.0.1:5173', 'http://localhost:5173'];

let winMgr: WindowManager | null = null;
let appTray: Tray | null = null;
let activeQuickNoteHotkey = '';
let isQuitting = false;
let activeDataDir: string | undefined;
let activeAddr: string | undefined;
let sidecarRestartAttempts = 0;
let sidecarRestarting = false;
const pendingDeepLinks: string[] = [];
const pendingExternalFiles: string[] = [];

async function startSidecarManaged(binaryPath: string, dataDir?: string, addr?: string) {
  activeDataDir = dataDir;
  activeAddr = addr;
  return sidecar.start({
    binaryPath,
    dataDir,
    addr,
    sessionToken,
    corsOrigins: CORS_ORIGINS,
    onExit: (code, signal) => {
      console.error(`[mote-sidecar] exited unexpectedly (code=${code}, signal=${signal})`);
      if (isQuitting || sidecarRestarting) return;
      if (sidecarRestartAttempts >= 3) {
        console.error('[mote-sidecar] exceeded max watchdog restart attempts (3)');
        if (!process.env.MOTE_E2E && !process.env.MOTE_BENCH_OUT) {
          dialog.showErrorBox(
            'Mote Local Engine Stopped',
            'The local storage engine exited repeatedly. Please restart Mote. Your SQLite database remains intact.',
          );
        }
        return;
      }
      const backoffMs = [500, 1500, 3000][sidecarRestartAttempts] ?? 3000;
      sidecarRestartAttempts += 1;
      sidecarRestarting = true;
      setTimeout(() => {
        if (isQuitting) return;
        void startSidecarManaged(binaryPath, activeDataDir, activeAddr)
          .then((info) => {
            sidecarRestarting = false;
            sidecarRestartAttempts = 0;
            winMgr?.broadcast('mote:vault-switched', {
              apiBaseUrl: info.url,
              apiToken: sessionToken,
              dataDir: info.data_dir,
            });
          })
          .catch((err) => {
            sidecarRestarting = false;
            console.error('[mote-sidecar] watchdog restart failed:', err);
          });
      }, backoffMs);
    },
  });
}

function parseCliArgs(argv: string[]): { dataDir?: string; addr?: string; deepLinks: string[]; mdFiles: string[] } {
  let dataDir: string | undefined;
  let addr: string | undefined;
  const deepLinks: string[] = [];
  const mdFiles: string[] = [];
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--data' && i + 1 < argv.length) {
      dataDir = argv[++i];
    } else if (a.startsWith('--data=')) {
      dataDir = a.slice('--data='.length);
    } else if (a === '--addr' && i + 1 < argv.length) {
      addr = argv[++i];
    } else if (a.startsWith('--addr=')) {
      addr = a.slice('--addr='.length);
    } else if (/^mote:\/\//i.test(a)) {
      deepLinks.push(a);
    } else if (/\.(md|markdown|mdown|mkd)$/i.test(a) && fs.existsSync(a)) {
      mdFiles.push(path.resolve(a));
    }
  }
  return { dataDir, addr, deepLinks, mdFiles };
}

function normalizeAccelerator(raw: string): string {
  const s = raw.trim();
  if (!s || /^(none|off|disabled)$/i.test(s)) return '';
  return s.replace(/\bCmd\b/gi, 'CommandOrControl').replace(/\bOpt\b/gi, 'Alt');
}

function registerQuickNoteHotkey(raw: string): { ok: boolean; error?: string } {
  if (activeQuickNoteHotkey) {
    try {
      globalShortcut.unregister(activeQuickNoteHotkey);
    } catch {
      // ignore
    }
    activeQuickNoteHotkey = '';
  }
  const acc = normalizeAccelerator(raw);
  if (!acc) return { ok: true };
  try {
    const ok = globalShortcut.register(acc, () => {
      winMgr?.toggleQuickNote();
    });
    if (!ok) {
      return { ok: false, error: `Shortcut "${acc}" is already in use by another application` };
    }
    activeQuickNoteHotkey = acc;
    return { ok: true };
  } catch (err) {
    return { ok: false, error: err instanceof Error ? err.message : String(err) };
  }
}

function buildAppMenu(): void {
  const sendCmd = (cmd: string) => {
    const target = BrowserWindow.getFocusedWindow() ?? winMgr?.getMainWindow();
    target?.webContents.send('mote:window-command', cmd);
  };

  const template: Electron.MenuItemConstructorOptions[] = [
    ...(process.platform === 'darwin'
      ? [
          {
            label: app.name,
            submenu: [
              { role: 'about' as const },
              { type: 'separator' as const },
              { label: 'Settings…', accelerator: 'CmdOrCtrl+,', click: () => sendCmd('open-settings') },
              { type: 'separator' as const },
              { role: 'services' as const },
              { type: 'separator' as const },
              { role: 'hide' as const },
              { role: 'hideOthers' as const },
              { role: 'unhide' as const },
              { type: 'separator' as const },
              { role: 'quit' as const },
            ],
          },
        ]
      : []),
    {
      label: 'File',
      submenu: [
        { label: 'New Note', accelerator: 'CmdOrCtrl+N', click: () => sendCmd('new-note') },
        { label: 'Quick Note', click: () => winMgr?.toggleQuickNote() },
        {
          label: 'Open Markdown File…',
          accelerator: 'CmdOrCtrl+O',
          click: async () => {
            const res = await dialog.showOpenDialog({
              title: 'Open Markdown File',
              properties: ['openFile'],
              filters: [{ name: 'Markdown', extensions: ['md', 'markdown', 'mdown', 'mkd'] }],
            });
            if (!res.canceled && res.filePaths[0]) {
              winMgr?.openExternalMarkdown(res.filePaths[0]);
            }
          },
        },
        { type: 'separator' },
        { label: 'Save', accelerator: 'CmdOrCtrl+S', click: () => sendCmd('save') },
        { label: 'Command Palette', accelerator: 'CmdOrCtrl+K', click: () => sendCmd('command-palette') },
        { type: 'separator' },
        process.platform === 'darwin' ? { role: 'close' } : { role: 'quit' },
      ],
    },
    {
      label: 'Edit',
      submenu: [
        { role: 'undo' },
        { role: 'redo' },
        { type: 'separator' },
        { role: 'cut' },
        { role: 'copy' },
        { role: 'paste' },
        { role: 'pasteAndMatchStyle' },
        { role: 'selectAll' },
        { type: 'separator' },
        { label: 'Find in Page', accelerator: 'CmdOrCtrl+F', click: () => sendCmd('find') },
        { label: 'Find and Replace', accelerator: 'CmdOrCtrl+Alt+F', click: () => sendCmd('find-replace') },
      ],
    },
    {
      label: 'View',
      submenu: [
        { label: 'Toggle Sidebar', accelerator: 'CmdOrCtrl+\\', click: () => sendCmd('toggle-sidebar') },
        { label: 'Toggle Split View', accelerator: 'CmdOrCtrl+Alt+\\', click: () => sendCmd('toggle-split') },
        { label: 'Toggle Hidden Space', accelerator: 'CmdOrCtrl+Shift+H', click: () => sendCmd('toggle-hidden') },
        { label: 'Knowledge Graph', click: () => sendCmd('open-graph') },
        { label: 'Keyboard Shortcuts', accelerator: 'CmdOrCtrl+/', click: () => sendCmd('open-shortcuts') },
        { type: 'separator' },
        { role: 'reload' },
        { role: 'toggleDevTools' },
        { type: 'separator' },
        { role: 'togglefullscreen' },
      ],
    },
    {
      label: 'Window',
      submenu: [
        { role: 'minimize' },
        { role: 'zoom' },
        ...(process.platform === 'darwin'
          ? [{ type: 'separator' as const }, { role: 'front' as const }]
          : [{ role: 'close' as const }]),
      ],
    },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

function handleDeepLink(rawUrl: string): void {
  const main = winMgr?.createOrFocusMain();
  if (main) {
    if (main.webContents.isLoading()) {
      main.webContents.once('did-finish-load', () => {
        if (!main.isDestroyed()) {
          main.webContents.send('mote:deep-link', rawUrl);
        }
      });
    } else {
      main.webContents.send('mote:deep-link', rawUrl);
    }
  } else {
    pendingDeepLinks.push(rawUrl);
  }
}

function registerIpcHandlers(binaryPath: string): void {
  ipcMain.handle('mote:get-bootstrap', () => {
    const info = sidecar.readyInfo;
    return {
      apiBaseUrl: info?.url ?? 'http://127.0.0.1:5230',
      apiToken: sessionToken,
      dataDir: info?.data_dir ?? '',
      version: info?.version ?? app.getVersion(),
      platform: process.platform,
      sidecarBootMs: sidecar.bootMs,
      appStartEpochMs,
      sidecarPid: sidecar.pid,
    };
  });

  ipcMain.handle('mote:open-quicknote', () => {
    winMgr?.toggleQuickNote();
  });

  ipcMain.handle('mote:close-quicknote', () => {
    winMgr?.hideQuickNote();
  });

  ipcMain.handle('mote:pin-note', (_ev, noteId: string) => {
    if (noteId) winMgr?.openPinnedNote(noteId);
  });

  ipcMain.handle('mote:unpin-note', (_ev, noteId: string) => {
    if (noteId) winMgr?.closePinnedNote(noteId);
  });

  ipcMain.handle('mote:open-external-md', async (_ev, filePath?: string) => {
    let target = filePath;
    if (!target) {
      const res = await dialog.showOpenDialog({
        title: 'Open Markdown File',
        properties: ['openFile'],
        filters: [{ name: 'Markdown', extensions: ['md', 'markdown', 'mdown', 'mkd'] }],
      });
      if (res.canceled || !res.filePaths[0]) return null;
      target = res.filePaths[0];
    }
    const canon = path.resolve(target);
    winMgr?.openExternalMarkdown(canon);
    return canon;
  });

  ipcMain.handle('mote:read-external-file', async (_ev, filePath: string) => {
    const canon = path.resolve(filePath);
    const [content, st] = await Promise.all([
      fs.promises.readFile(canon, 'utf8'),
      fs.promises.stat(canon),
    ]);
    return { content, mtimeMs: st.mtimeMs };
  });

  ipcMain.handle('mote:write-external-file', async (_ev, filePath: string, content: string) => {
    const canon = path.resolve(filePath);
    await fs.promises.writeFile(canon, content, 'utf8');
    const st = await fs.promises.stat(canon);
    return { mtimeMs: st.mtimeMs };
  });

  ipcMain.handle('mote:pick-folder', async (_ev, title?: string, defaultPath?: string) => {
    const res = await dialog.showOpenDialog({
      title: title || 'Select Folder',
      defaultPath: defaultPath || undefined,
      properties: ['openDirectory', 'createDirectory'],
    });
    return res.canceled ? null : res.filePaths[0] ?? null;
  });

  ipcMain.handle('mote:pick-files', async (_ev, opts?: { title?: string; filters?: Electron.FileFilter[]; multi?: boolean }) => {
    const props: Array<'openFile' | 'multiSelections'> = ['openFile'];
    if (opts?.multi) props.push('multiSelections');
    const res = await dialog.showOpenDialog({
      title: opts?.title || 'Select File',
      filters: opts?.filters,
      properties: props,
    });
    return res.canceled ? [] : res.filePaths;
  });

  ipcMain.handle(
    'mote:save-file',
    async (_ev, opts: { title?: string; defaultPath?: string; content: string | Uint8Array; filters?: Electron.FileFilter[] }) => {
      const res = await dialog.showSaveDialog({
        title: opts.title || 'Save File',
        defaultPath: opts.defaultPath,
        filters: opts.filters,
      });
      if (res.canceled || !res.filePath) return null;
      if (typeof opts.content === 'string') {
        await fs.promises.writeFile(res.filePath, opts.content, 'utf8');
      } else {
        await fs.promises.writeFile(res.filePath, Buffer.from(opts.content));
      }
      return res.filePath;
    },
  );

  ipcMain.handle('mote:export-pdf', async (ev, defaultFilename?: string) => {
    const win = BrowserWindow.fromWebContents(ev.sender);
    if (!win) return null;
    const res = await dialog.showSaveDialog(win, {
      title: 'Export PDF',
      defaultPath: defaultFilename || 'note.pdf',
      filters: [{ name: 'PDF Document', extensions: ['pdf'] }],
    });
    if (res.canceled || !res.filePath) return null;
    const pdfBuffer = await win.webContents.printToPDF({
      printBackground: true,
      pageSize: 'A4',
      margins: { top: 0.5, bottom: 0.5, left: 0.5, right: 0.5 },
    });
    await fs.promises.writeFile(res.filePath, pdfBuffer);
    return res.filePath;
  });

  ipcMain.handle('mote:switch-vault', async (_ev, dataDir: string) => {
    winMgr?.destroyAllSecondary();
    sidecarRestartAttempts = 0;
    const info = await startSidecarManaged(binaryPath, dataDir, activeAddr);
    winMgr?.broadcast('mote:vault-switched', { apiBaseUrl: info.url, apiToken: sessionToken, dataDir: info.data_dir });
    return { apiBaseUrl: info.url, apiToken: sessionToken, dataDir: info.data_dir };
  });

  ipcMain.handle('mote:apply-hotkey', (_ev, hotkey: string) => {
    return registerQuickNoteHotkey(hotkey);
  });

  ipcMain.handle('mote:set-opaque', (_ev, opaque: boolean) => {
    winMgr?.setOpaqueWindow(Boolean(opaque));
  });

  ipcMain.handle('mote:set-hide-on-close', (_ev, hide: boolean) => {
    winMgr?.setHideOnClose(Boolean(hide));
  });

  ipcMain.handle('mote:set-spellcheck', (_ev, enabled: boolean) => {
    winMgr?.setSpellcheck(Boolean(enabled));
  });

  ipcMain.handle('mote:set-theme', (_ev, mode: 'system' | 'light' | 'dark') => {
    nativeTheme.themeSource = mode;
  });

  ipcMain.handle('mote:open-external-url', async (_ev, url: string) => {
    if (/^https?:\/\//i.test(url) || /^mailto:/i.test(url)) {
      await shell.openExternal(url);
    }
  });

  ipcMain.handle('mote:show-in-folder', (_ev, targetPath: string) => {
    if (targetPath) shell.showItemInFolder(path.resolve(targetPath));
  });

  ipcMain.handle(
    'mote:relaunch-after-update',
    async (
      _ev,
      opts?: { targetPath?: string; installerPath?: string; relaunchNeeded?: boolean },
    ): Promise<{ ok: boolean; canceled?: boolean; error?: string }> => {
      if (winMgr && !winMgr.confirmCloseDirtyExternalWindows()) {
        return { ok: false, canceled: true };
      }

      if (opts?.relaunchNeeded === false) {
        const installer = (opts.installerPath || '').trim();
        if (installer) {
          const openErr = await shell.openPath(installer);
          if (openErr) {
            shell.showItemInFolder(path.resolve(installer));
          }
        }
        return { ok: true };
      }

      const findMacAppBundle = (rawPath?: string): string | null => {
        const clean = (rawPath || '').trim();
        if (!clean) return null;
        const resolved = path.resolve(clean);
        if (resolved.toLowerCase().endsWith('.app') && fs.existsSync(resolved)) {
          return resolved;
        }
        let dir = path.dirname(resolved);
        for (let depth = 0; depth < 5; depth++) {
          const parent = path.dirname(dir);
          if (path.basename(dir) === 'Contents' && parent.toLowerCase().endsWith('.app') && fs.existsSync(parent)) {
            return parent;
          }
          if (parent === dir) break;
          dir = parent;
        }
        return null;
      };

      const rawTarget = (opts?.targetPath || '').trim();
      const macAppBundle =
        process.platform === 'darwin'
          ? findMacAppBundle(rawTarget) ?? findMacAppBundle(process.execPath)
          : null;
      const resolvedExe =
        rawTarget && fs.existsSync(rawTarget)
          ? rawTarget
          : process.env.APPIMAGE && fs.existsSync(process.env.APPIMAGE)
            ? process.env.APPIMAGE
            : process.execPath;

      // Return immediately so the renderer IPC promise resolves before windows close,
      // then cleanly stop the sidecar, release Electron's single-instance lock, spawn
      // a detached PID-waiting relauncher, and exit so the newly installed app opens cleanly.
      setImmediate(() => {
        void (async () => {
          isQuitting = true;
          winMgr?.setQuitting(true);
          try {
            globalShortcut.unregisterAll();
          } catch {
            // ignore
          }
          if (appTray && !appTray.isDestroyed()) {
            appTray.destroy();
            appTray = null;
          }
          for (const w of BrowserWindow.getAllWindows()) {
            if (!w.isDestroyed()) w.destroy();
          }

          await sidecar.stop().catch(() => {});
          try {
            app.releaseSingleInstanceLock();
          } catch {
            // ignore
          }

          try {
            if (process.platform === 'darwin' && macAppBundle) {
              const child = spawn(
                '/bin/sh',
                [
                  '-c',
                  'pid="$1"; app="$2"; i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done; sleep 0.2; open -n "$app" || open "$app"',
                  '_',
                  String(process.pid),
                  macAppBundle,
                ],
                { detached: true, stdio: 'ignore' },
              );
              child.unref();
            } else if (process.platform === 'linux' && app.isPackaged && resolvedExe) {
              const child = spawn(
                '/bin/sh',
                [
                  '-c',
                  'pid="$1"; exe="$2"; i=0; while kill -0 "$pid" 2>/dev/null && [ "$i" -lt 100 ]; do sleep 0.1; i=$((i+1)); done; sleep 0.2; exec "$exe"',
                  '_',
                  String(process.pid),
                  resolvedExe,
                ],
                { detached: true, stdio: 'ignore' },
              );
              child.unref();
            } else if (process.platform === 'win32' && app.isPackaged && resolvedExe) {
              app.relaunch({ execPath: resolvedExe });
            } else {
              app.relaunch();
            }
          } catch (err) {
            console.error('[mote] failed to spawn relaunch helper:', err);
          }

          app.exit(0);
        })();
      });

      return { ok: true };
    },
  );

  const resolveBlobDiskPath = (hash: string): string | null => {
    const clean = (hash || '').replace(/[^a-fA-F0-9]/g, '');
    const dataDir = sidecar.readyInfo?.data_dir;
    if (!clean || clean.length < 16 || !dataDir) return null;
    const disk = path.join(dataDir, 'assets', clean.slice(0, 2), clean.slice(2, 4), clean);
    return fs.existsSync(disk) ? disk : null;
  };

  ipcMain.handle('mote:open-blob', async (_ev, hash: string, filename?: string) => {
    const disk = resolveBlobDiskPath(hash);
    if (!disk) return { ok: false, error: 'Attachment file not found on disk' };
    try {
      let target = disk;
      const ext = filename ? path.extname(filename) : '';
      if (ext && /^[.a-zA-Z0-9_-]{2,12}$/.test(ext)) {
        const safeBase = path.basename(filename || hash).replace(/[/\\:*?"<>|]/g, '_');
        const previewDir = path.join(os.tmpdir(), 'mote-open-preview');
        fs.mkdirSync(previewDir, { recursive: true });
        target = path.join(previewDir, `${hash.slice(0, 12)}-${safeBase}`);
        if (!fs.existsSync(target)) {
          fs.copyFileSync(disk, target);
        }
      }
      const errMsg = await shell.openPath(target);
      return errMsg ? { ok: false, error: errMsg } : { ok: true };
    } catch (err) {
      return { ok: false, error: err instanceof Error ? err.message : String(err) };
    }
  });

  ipcMain.handle('mote:reveal-blob', (_ev, hash: string) => {
    const disk = resolveBlobDiskPath(hash);
    if (!disk) return { ok: false, error: 'Attachment file not found on disk' };
    shell.showItemInFolder(disk);
    return { ok: true };
  });

  ipcMain.handle('mote:set-always-on-top', (ev, val: boolean) => {
    const win = BrowserWindow.fromWebContents(ev.sender);
    if (!win || win.isDestroyed()) return false;
    win.setAlwaysOnTop(Boolean(val));
    return win.isAlwaysOnTop();
  });

  ipcMain.handle('mote:open-note-in-main', (_ev, noteId: string) => {
    if (noteId) winMgr?.openNoteInMain(noteId);
  });

  ipcMain.handle('mote:set-window-title', (ev, title: string) => {
    const win = BrowserWindow.fromWebContents(ev.sender);
    if (win && !win.isDestroyed()) win.setTitle(title || 'Mote');
  });

  ipcMain.handle('mote:set-document-edited', (ev, edited: boolean) => {
    const win = BrowserWindow.fromWebContents(ev.sender);
    if (win && !win.isDestroyed()) winMgr?.setDocumentEdited(win, Boolean(edited));
  });

  ipcMain.handle('mote:get-perf-snapshot', () => {
    const raw = app.getAppMetrics();
    const metrics = raw.map((m) => ({
      pid: m.pid,
      type: m.type,
      cpuPercent: Number(m.cpu.percentCPUUsage.toFixed(2)),
      workingSetMB: Number(((m.memory.workingSetSize ?? 0) / 1024).toFixed(2)),
      privateMB: Number(((m.memory.privateBytes ?? 0) / 1024).toFixed(2)),
    }));
    const totalWorkingSetMB = Number(metrics.reduce((acc, m) => acc + m.workingSetMB, 0).toFixed(2));
    return {
      metrics,
      totalWorkingSetMB,
      sidecarPid: sidecar.pid,
      sidecarBootMs: sidecar.bootMs,
      appStartEpochMs,
    };
  });

  ipcMain.on('mote:renderer-ready', (_ev, payload: { firstPaintMs: number; route: string }) => {
    if (process.env.MOTE_BENCH_LOG === '1') {
      const totalColdMs = Date.now() - appStartEpochMs;
      console.log(
        JSON.stringify({
          event: 'renderer_ready',
          route: payload.route,
          firstPaintMs: payload.firstPaintMs,
          sidecarBootMs: sidecar.bootMs,
          totalColdMs,
          electronMetrics: app.getAppMetrics().map((m) => ({
            pid: m.pid,
            type: m.type,
            workingSetMB: Number(((m.memory.workingSetSize ?? 0) / 1024).toFixed(2)),
          })),
          sidecarPid: sidecar.pid,
        }),
      );
    }
  });
}

// Single-instance lock (skip when MOTE_ALLOW_MULTI_INSTANCE=1 for isolated benchmarks)
const allowMulti = process.env.MOTE_ALLOW_MULTI_INSTANCE === '1';
const gotLock = allowMulti ? true : app.requestSingleInstanceLock();
if (!gotLock) {
  app.quit();
} else {
  app.on('second-instance', (_event, argv) => {
    const parsed = parseCliArgs(argv);
    if (parsed.deepLinks.length > 0) {
      for (const u of parsed.deepLinks) handleDeepLink(u);
    } else if (parsed.mdFiles.length > 0) {
      for (const f of parsed.mdFiles) winMgr?.openExternalMarkdown(f);
    } else {
      winMgr?.createOrFocusMain();
    }
  });

  app.on('open-url', (event, rawUrl) => {
    event.preventDefault();
    handleDeepLink(rawUrl);
  });

  app.on('open-file', (event, filePath) => {
    event.preventDefault();
    if (winMgr) {
      winMgr.openExternalMarkdown(filePath);
    } else {
      pendingExternalFiles.push(filePath);
    }
  });

  app.setAsDefaultProtocolClient('mote');

  app.whenReady().then(async () => {
    const cli = parseCliArgs(process.argv.slice(1));
    const devServerUrl = process.env.MOTE_DEV_URL || null;
    if (!devServerUrl) {
      const distDir = path.join(app.getAppPath(), 'dist');
      mountAppStaticProtocol(distDir);
    }
    mountAssetProtocol(
      () => sidecar.readyInfo?.url ?? 'http://127.0.0.1:5230',
      () => sessionToken,
    );

    const binaryPath =
      process.env.MOTE_SIDECAR_BIN ||
      resolveSidecarBinaryPath(app.isPackaged, process.resourcesPath, app.getAppPath());

    const ready = await startSidecarManaged(
      binaryPath,
      cli.dataDir || process.env.MOTE_DATA_DIR || undefined,
      cli.addr || process.env.MOTE_ADDR || undefined,
    );

    // Fetch desktop settings + UI prefs from sidecar so window chrome & hotkey apply before first paint
    let opaqueWindow = false;
    let hideOnClose = true;
    let spellcheck = false;
    let hotkey = 'Alt+Space';
    try {
      const [settingsRes, prefsRes] = await Promise.all([
        fetch(`${ready.url}/api/v1/desktop/settings`, { headers: authHeaders() }),
        fetch(`${ready.url}/api/v1/ui-prefs`, { headers: authHeaders() }),
      ]);
      if (settingsRes.ok) {
        const ds = (await settingsRes.json()) as {
          quicknote_hotkey?: string;
          hide_on_close?: boolean;
          spellcheck?: boolean;
        };
        if (typeof ds.quicknote_hotkey === 'string') hotkey = ds.quicknote_hotkey;
        if (typeof ds.hide_on_close === 'boolean') hideOnClose = ds.hide_on_close;
        if (typeof ds.spellcheck === 'boolean') spellcheck = ds.spellcheck;
      }
      if (prefsRes.ok) {
        const prefs = (await prefsRes.json()) as { opaque_window?: boolean; theme_mode?: 'system' | 'light' | 'dark' };
        opaqueWindow = Boolean(prefs.opaque_window);
        if (prefs.theme_mode === 'light' || prefs.theme_mode === 'dark' || prefs.theme_mode === 'system') {
          nativeTheme.themeSource = prefs.theme_mode;
        }
      }
    } catch {
      // use safe defaults
    }

    try {
      session.defaultSession.setSpellCheckerEnabled(spellcheck);
    } catch {
      // ignore
    }

    const preloadPath = path.join(__dirname, 'preload.cjs');
    const iconCandidate = path.join(app.getAppPath(), '..', 'build', 'icons', 'mote-icon-256.png');

    winMgr = new WindowManager({
      preloadPath,
      devServerUrl,
      iconPath: fs.existsSync(iconCandidate) ? iconCandidate : undefined,
      opaqueWindow,
      hideOnClose,
      spellcheck,
    });

    // Privacy lock on OS screen lock or sleep: lock encrypted sync & exit Hidden Space immediately
    const triggerPrivacyLock = () => {
      winMgr?.broadcast('mote:window-command', 'privacy-lock');
      const base = sidecar.readyInfo?.url;
      if (base) {
        void fetch(`${base}/api/v1/sync/lock`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', ...authHeaders() },
          body: '{}',
        }).catch(() => {});
      }
    };
    powerMonitor.on('lock-screen', triggerPrivacyLock);
    powerMonitor.on('suspend', triggerPrivacyLock);

    registerIpcHandlers(binaryPath);
    buildAppMenu();
    if (!process.env.MOTE_E2E) {
      registerQuickNoteHotkey(hotkey);
    }

    // Lightweight System Tray / Menu Bar icon (skip during automated benchmark / E2E runs)
    if (!process.env.MOTE_BENCH_OUT && !process.env.MOTE_E2E) {
      try {
        const trayIconCandidates = [
          path.join(process.resourcesPath || '', 'mote-icon-256.png'),
          iconCandidate,
          path.join(app.getAppPath(), 'build', 'icons', 'mote-icon-256.png'),
        ];
        const trayImgPath = trayIconCandidates.find((p) => p && fs.existsSync(p));
        let img = trayImgPath ? nativeImage.createFromPath(trayImgPath) : nativeImage.createEmpty();
        if (!img.isEmpty()) {
          img = img.resize({ width: 18, height: 18 });
          if (process.platform === 'darwin') img.setTemplateImage(true);
          appTray = new Tray(img);
          appTray.setToolTip('Mote');
          appTray.setContextMenu(
            Menu.buildFromTemplate([
              { label: 'Open Mote', click: () => winMgr?.createOrFocusMain() },
              { label: 'Quick Note', click: () => winMgr?.toggleQuickNote() },
              { type: 'separator' },
              { label: 'Quit Mote', click: () => app.quit() },
            ]),
          );
          appTray.on('click', () => {
            if (process.platform !== 'darwin') winMgr?.createOrFocusMain();
          });
        }
      } catch {
        // Tray icon is optional; ignore on headless/non-tray hosts
      }
    }

    const allMd = [...pendingExternalFiles, ...cli.mdFiles];
    if (allMd.length > 0 && cli.deepLinks.length === 0 && pendingDeepLinks.length === 0) {
      for (const f of allMd) winMgr.openExternalMarkdown(f);
    } else {
      const mainWin = winMgr.createOrFocusMain();
      const allLinks = [...pendingDeepLinks, ...cli.deepLinks];
      pendingDeepLinks.length = 0;
      if (allLinks.length > 0) {
        mainWin.webContents.once('did-finish-load', () => {
          if (!mainWin.isDestroyed()) {
            for (const u of allLinks) mainWin.webContents.send('mote:deep-link', u);
          }
        });
      }

      // Optional automated end-to-end benchmark harness (zero overhead unless MOTE_BENCH_OUT is set)
      const benchOutPath = process.env.MOTE_BENCH_OUT;
      if (benchOutPath) {
        void runIntegratedBenchmark(mainWin, benchOutPath, ready.url).finally(() => {
          isQuitting = true;
          winMgr?.setQuitting(true);
          app.quit();
        });
      }
    }

    app.on('activate', () => {
      winMgr?.createOrFocusMain();
    });
  }).catch((err) => {
    console.error('[mote] fatal startup error:', err);
    dialog.showErrorBox('Mote failed to start', err instanceof Error ? err.message : String(err));
    app.quit();
  });

  app.on('before-quit', (event) => {
    if (winMgr && !winMgr.confirmCloseDirtyExternalWindows()) {
      event.preventDefault();
      return;
    }
    isQuitting = true;
    winMgr?.setQuitting(true);
    globalShortcut.unregisterAll();
    if (appTray && !appTray.isDestroyed()) {
      appTray.destroy();
      appTray = null;
    }
  });

  app.on('will-quit', (event) => {
    if (sidecar.pid) {
      event.preventDefault();
      void sidecar.stop().finally(() => {
        app.exit(0);
      });
    }
  });

  app.on('window-all-closed', () => {
    if (process.platform !== 'darwin') {
      app.quit();
    }
  });
}

function readOsRssMB(pids: number[]): { totalMB: number; byPid: Record<number, number> } {
  const valid = [...new Set(pids.filter((p) => Number.isFinite(p) && p > 0))];
  if (valid.length === 0) return { totalMB: 0, byPid: {} };
  try {
    const out = execFileSync('ps', ['-o', 'pid=,rss=', '-p', valid.join(',')], { encoding: 'utf8' });
    const byPid: Record<number, number> = {};
    let totalKB = 0;
    for (const line of out.trim().split('\n')) {
      const m = /^\s*(\d+)\s+(\d+)/.exec(line);
      if (m) {
        const pid = Number(m[1]);
        const kb = Number(m[2]);
        byPid[pid] = Number((kb / 1024).toFixed(2));
        totalKB += kb;
      }
    }
    return { totalMB: Number((totalKB / 1024).toFixed(2)), byPid };
  } catch {
    return { totalMB: 0, byPid: {} };
  }
}

async function requestExternalFootprint(
  label: string,
  electronProcs: Array<{ pid: number; type: string }>,
  sidecarPid: number | null,
): Promise<{
  electronPhysFootprintMB: number;
  electronByTypeFootprintMB: Record<string, number>;
  sidecarPhysFootprintMB: number;
  combinedPhysFootprintMB: number;
}> {
  const fpUrl = process.env.MOTE_BENCH_FP_URL;
  if (!fpUrl) {
    return {
      electronPhysFootprintMB: 0,
      electronByTypeFootprintMB: {},
      sidecarPhysFootprintMB: 0,
      combinedPhysFootprintMB: 0,
    };
  }
  try {
    const res = await fetch(fpUrl, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ label, electronProcs, sidecarPid }),
    });
    if (res.ok) {
      return (await res.json()) as {
        electronPhysFootprintMB: number;
        electronByTypeFootprintMB: Record<string, number>;
        sidecarPhysFootprintMB: number;
        combinedPhysFootprintMB: number;
      };
    }
  } catch {
    // ignore
  }
  return {
    electronPhysFootprintMB: 0,
    electronByTypeFootprintMB: {},
    sidecarPhysFootprintMB: 0,
    combinedPhysFootprintMB: 0,
  };
}

async function sampleProcessMemory(apiUrl: string, label = 'sample') {
  const raw = app.getAppMetrics();
  const electronPids = raw.map((m) => m.pid);
  const sidecarPid = sidecar.pid;
  const electronOs = readOsRssMB(electronPids);
  const sidecarOs = sidecarPid ? readOsRssMB([sidecarPid]) : { totalMB: 0, byPid: {} };
  const fp = await requestExternalFootprint(
    label,
    raw.map((m) => ({ pid: m.pid, type: m.type })),
    sidecarPid,
  );
  let sidecarHeapMB = 0;
  let sidecarSysMB = 0;
  try {
    const res = await fetch(`${apiUrl}/api/v1/sidecar/metrics`, { headers: authHeaders() });
    if (res.ok) {
      const m = (await res.json()) as { heap_alloc_mb?: number; sys_mb?: number };
      sidecarHeapMB = Number((m.heap_alloc_mb ?? 0).toFixed(2));
      sidecarSysMB = Number((m.sys_mb ?? 0).toFixed(2));
    }
  } catch {
    // ignore
  }
  return {
    electronProcessCount: raw.length,
    electronPhysFootprintMB: fp.electronPhysFootprintMB,
    electronByTypeFootprintMB: fp.electronByTypeFootprintMB,
    sidecarPhysFootprintMB: fp.sidecarPhysFootprintMB,
    combinedPhysFootprintMB: fp.combinedPhysFootprintMB,
    electronRssMB: electronOs.totalMB,
    sidecarRssMB: sidecarOs.totalMB,
    sidecarHeapMB,
    sidecarSysMB,
  };
}

async function runIntegratedBenchmark(mainWin: BrowserWindow, outPath: string, apiUrl: string): Promise<void> {
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  let firstPaintMs = 0;

  await new Promise<void>((resolve) => {
    const onReady = (_ev: Electron.IpcMainEvent, payload: { firstPaintMs: number }) => {
      firstPaintMs = Date.now() - appStartEpochMs;
      ipcMain.removeListener('mote:renderer-ready', onReady);
      resolve();
    };
    ipcMain.on('mote:renderer-ready', onReady);
    setTimeout(() => {
      ipcMain.removeListener('mote:renderer-ready', onReady);
      resolve();
    }, 15_000);
  });

  await sleep(1500);
  const idleHomeMem = await sampleProcessMemory(apiUrl, 'idleHome');

  // Discover seeded benchmark items from sidecar
  const wsRes = await fetch(`${apiUrl}/api/v1/workspace`, { headers: authHeaders() });
  const ws = (await wsRes.json()) as {
    notes: Array<{ id: string; title: string; deleted_at?: number | null; database_id?: string | null }>;
    databases: Array<{ id: string; name: string; deleted_at?: number | null }>;
    whiteboards: Array<{ id: string; title: string; deleted_at?: number | null; is_embedded?: boolean }>;
  };
  const activeNotes = ws.notes.filter((n) => !n.deleted_at && !n.database_id);
  const longNote = activeNotes.find((n) => n.title.includes('BENCH_LONG_DOC')) ?? activeNotes[0];
  const htmlNote = activeNotes.find((n) => n.title.includes('BENCH_HTML_BLOCKS')) ?? activeNotes[1] ?? activeNotes[0];
  const benchCol = ws.databases.find((d) => !d.deleted_at);
  const benchBoard = ws.whiteboards.find((w) => !w.deleted_at && !w.is_embedded);

  const exec = <T>(code: string): Promise<T> => mainWin.webContents.executeJavaScript(code, true) as Promise<T>;

  // 1. Long 300-block document open + continuous scroll + typing
  let longDocScroll = null;
  let longDocMem = null;
  let typingBench = null;
  if (longNote) {
    await exec(`window.__moteBench.navigate({ kind: 'note', noteId: ${JSON.stringify(longNote.id)} })`);
    await sleep(1000);
    longDocScroll = await exec(`window.__moteBench.measureScroll('[data-mote-scroll="primary"]', 120)`);
    typingBench = await exec(`window.__moteBench.measureTyping(60)`);
    longDocMem = await sampleProcessMemory(apiUrl, 'longDoc300Blocks');
  }

  // 2. 6-Live-HTML-Blocks document open + continuous scroll
  let htmlDocScroll = null;
  let htmlDocMem = null;
  if (htmlNote) {
    await exec(`window.__moteBench.navigate({ kind: 'note', noteId: ${JSON.stringify(htmlNote.id)} })`);
    await sleep(1400);
    htmlDocScroll = await exec(`window.__moteBench.measureScroll('[data-mote-scroll="primary"]', 120)`);
    htmlDocMem = await sampleProcessMemory(apiUrl, 'htmlBlocks6Live');
  }

  // 3. Collection (80 records) + virtualized scroll FPS
  let collectionScroll = null;
  let collectionMem = null;
  if (benchCol) {
    await exec(`window.__moteBench.navigate({ kind: 'collection', collectionId: ${JSON.stringify(benchCol.id)} })`);
    await sleep(900);
    collectionScroll = await exec(`window.__moteBench.measureScroll('[data-mote-scroll="primary"]', 90)`);
    collectionMem = await sampleProcessMemory(apiUrl, 'collection80Rows');
  }

  // 4. Infinite Canvas + rAF direct-DOM pan/zoom FPS
  let canvasPan = null;
  let canvasMem = null;
  if (benchBoard) {
    await exec(`window.__moteBench.navigate({ kind: 'whiteboard', whiteboardId: ${JSON.stringify(benchBoard.id)} })`);
    await sleep(900);
    canvasPan = await exec(`window.__moteBench.measureCanvasPan(90)`);
    canvasMem = await sampleProcessMemory(apiUrl, 'infiniteCanvas');
  }

  // 5. 25x Note Switch Latency
  const switchIds = activeNotes.slice(0, 25).map((n) => n.id);
  const noteSwitchBench =
    switchIds.length > 0 ? await exec(`window.__moteBench.measureNoteSwitches(${JSON.stringify(switchIds)})`) : null;

  // 6. 20x Hybrid FTS5 Search Latency
  const queries = [
    'architecture', 'sqlite', 'latency', 'roadmap', 'html', 'dashboard', 'sync', 'encryption',
    'mermaid', 'canvas', 'collection', 'electron', 'sidecar', 'memory', 'benchmark', 'notes',
    'wikilink', 'template', 'comment', 'performance',
  ];
  const searchBench = await exec(`window.__moteBench.measureSearch(${JSON.stringify(queries)})`);

  // 7. Quick Note open -> measure delta -> hide -> settle on Home to verify zero leaks & GPU purge
  winMgr?.toggleQuickNote();
  await sleep(900);
  const quickNoteOpenMem = await sampleProcessMemory(apiUrl, 'withQuickNoteOpen');
  winMgr?.hideQuickNote();
  await exec(`window.__moteBench.navigate({ kind: 'home' })`);
  await sleep(2200);
  const settledAfterWorkloadMem = await sampleProcessMemory(apiUrl, 'settledAfterWorkload');

  const report = {
    timestamp: new Date().toISOString(),
    platform: `${process.platform}/${process.arch}`,
    electronVersion: process.versions.electron,
    chromeVersion: process.versions.chrome,
    startup: {
      sidecarBootMs: sidecar.bootMs,
      totalColdToFirstPaintMs: firstPaintMs,
    },
    memory: {
      idleHome: idleHomeMem,
      longDoc300Blocks: longDocMem,
      htmlBlocks6Live: htmlDocMem,
      collection80Rows: collectionMem,
      infiniteCanvas: canvasMem,
      withQuickNoteOpen: quickNoteOpenMem,
      settledAfterWorkload: settledAfterWorkloadMem,
    },
    rendering: {
      longDoc300BlocksScroll: longDocScroll,
      htmlBlocks6LiveScroll: htmlDocScroll,
      collection80RowsScroll: collectionScroll,
      infiniteCanvasPanZoom: canvasPan,
      typing60Chars: typingBench,
      noteSwitch25x: noteSwitchBench,
      hybridSearch20x: searchBench,
    },
  };

  fs.writeFileSync(outPath, JSON.stringify(report, null, 2));
}
