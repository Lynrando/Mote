import { contextBridge, ipcRenderer, webFrame } from 'electron';

export interface MoteDesktopBridge {
  readonly platform: NodeJS.Platform;
  readonly isElectron: true;
  getBootstrap: () => Promise<{
    apiBaseUrl: string;
    apiToken: string;
    dataDir: string;
    version: string;
    platform: NodeJS.Platform;
    sidecarBootMs: number;
    appStartEpochMs: number;
    sidecarPid: number | null;
  }>;
  openQuickNote: () => Promise<void>;
  closeQuickNote: () => Promise<void>;
  pinNote: (noteId: string) => Promise<void>;
  unpinNote: (noteId: string) => Promise<void>;
  openExternalMarkdown: (filePath?: string) => Promise<string | null>;
  readExternalFile: (filePath: string) => Promise<{ content: string; mtimeMs: number }>;
  writeExternalFile: (filePath: string, content: string) => Promise<{ mtimeMs: number }>;
  pickFolder: (title?: string, defaultPath?: string) => Promise<string | null>;
  pickFiles: (opts?: {
    title?: string;
    filters?: Array<{ name: string; extensions: string[] }>;
    multi?: boolean;
  }) => Promise<string[]>;
  saveFile: (opts: {
    title?: string;
    defaultPath?: string;
    content: string | Uint8Array;
    filters?: Array<{ name: string; extensions: string[] }>;
  }) => Promise<string | null>;
  exportCurrentPagePDF: (defaultFilename?: string) => Promise<string | null>;
  switchVault: (dataDir: string) => Promise<{ apiBaseUrl: string; apiToken: string; dataDir: string }>;
  applyQuickNoteHotkey: (hotkey: string) => Promise<{ ok: boolean; error?: string }>;
  setOpaqueWindow: (opaque: boolean) => Promise<void>;
  setHideOnClose: (hide: boolean) => Promise<void>;
  setSpellcheck: (enabled: boolean) => Promise<void>;
  setNativeTheme: (mode: 'system' | 'light' | 'dark') => Promise<void>;
  openExternalUrl: (url: string) => Promise<void>;
  showItemInFolder: (targetPath: string) => Promise<void>;
  relaunchAfterUpdate: (opts?: {
    targetPath?: string;
    installerPath?: string;
    relaunchNeeded?: boolean;
  }) => Promise<{ ok: boolean; canceled?: boolean; error?: string }>;
  openBlob: (hash: string, filename?: string) => Promise<{ ok: boolean; error?: string }>;
  revealBlob: (hash: string) => Promise<{ ok: boolean; error?: string }>;
  setAlwaysOnTop: (val: boolean) => Promise<boolean>;
  openNoteInMain: (noteId: string) => Promise<void>;
  setWindowTitle: (title: string) => Promise<void>;
  setDocumentEdited: (edited: boolean) => Promise<void>;
  clearMemoryCache: () => void;
  getPerfSnapshot: () => Promise<{
    metrics: Array<{
      pid: number;
      type: string;
      cpuPercent: number;
      workingSetMB: number;
      privateMB: number;
    }>;
    totalWorkingSetMB: number;
    sidecarPid: number | null;
    sidecarBootMs: number;
    appStartEpochMs: number;
  }>;
  reportRendererReady: (metrics: { firstPaintMs: number; route: string }) => void;
  onDeepLink: (cb: (url: string) => void) => () => void;
  onExternalFileChanged: (cb: (payload: { filePath: string; mtimeMs: number }) => void) => () => void;
  onVaultSwitched: (cb: (payload: { apiBaseUrl: string; apiToken: string; dataDir: string }) => void) => () => void;
  onWindowCommand: (cb: (cmd: string) => void) => () => void;
}

const bridge: MoteDesktopBridge = {
  platform: process.platform,
  isElectron: true,
  getBootstrap: () => ipcRenderer.invoke('mote:get-bootstrap'),
  openQuickNote: () => ipcRenderer.invoke('mote:open-quicknote'),
  closeQuickNote: () => ipcRenderer.invoke('mote:close-quicknote'),
  pinNote: (noteId) => ipcRenderer.invoke('mote:pin-note', noteId),
  unpinNote: (noteId) => ipcRenderer.invoke('mote:unpin-note', noteId),
  openExternalMarkdown: (filePath) => ipcRenderer.invoke('mote:open-external-md', filePath),
  readExternalFile: (filePath) => ipcRenderer.invoke('mote:read-external-file', filePath),
  writeExternalFile: (filePath, content) => ipcRenderer.invoke('mote:write-external-file', filePath, content),
  pickFolder: (title, defaultPath) => ipcRenderer.invoke('mote:pick-folder', title, defaultPath),
  pickFiles: (opts) => ipcRenderer.invoke('mote:pick-files', opts),
  saveFile: (opts) => ipcRenderer.invoke('mote:save-file', opts),
  exportCurrentPagePDF: (defaultFilename) => ipcRenderer.invoke('mote:export-pdf', defaultFilename),
  switchVault: (dataDir) => ipcRenderer.invoke('mote:switch-vault', dataDir),
  applyQuickNoteHotkey: (hotkey) => ipcRenderer.invoke('mote:apply-hotkey', hotkey),
  setOpaqueWindow: (opaque) => ipcRenderer.invoke('mote:set-opaque', opaque),
  setHideOnClose: (hide) => ipcRenderer.invoke('mote:set-hide-on-close', hide),
  setSpellcheck: (enabled) => ipcRenderer.invoke('mote:set-spellcheck', enabled),
  setNativeTheme: (mode) => ipcRenderer.invoke('mote:set-theme', mode),
  openExternalUrl: (url) => ipcRenderer.invoke('mote:open-external-url', url),
  showItemInFolder: (targetPath) => ipcRenderer.invoke('mote:show-in-folder', targetPath),
  relaunchAfterUpdate: (opts) => ipcRenderer.invoke('mote:relaunch-after-update', opts),
  openBlob: (hash, filename) => ipcRenderer.invoke('mote:open-blob', hash, filename),
  revealBlob: (hash) => ipcRenderer.invoke('mote:reveal-blob', hash),
  setAlwaysOnTop: (val) => ipcRenderer.invoke('mote:set-always-on-top', val),
  openNoteInMain: (noteId) => ipcRenderer.invoke('mote:open-note-in-main', noteId),
  setWindowTitle: (title) => ipcRenderer.invoke('mote:set-window-title', title),
  setDocumentEdited: (edited) => ipcRenderer.invoke('mote:set-document-edited', edited),
  clearMemoryCache: () => {
    try {
      webFrame.clearCache();
    } catch {
      // ignore
    }
  },
  getPerfSnapshot: () => ipcRenderer.invoke('mote:get-perf-snapshot'),
  reportRendererReady: (metrics) => ipcRenderer.send('mote:renderer-ready', metrics),
  onDeepLink: (cb) => {
    const handler = (_ev: Electron.IpcRendererEvent, url: string) => cb(url);
    ipcRenderer.on('mote:deep-link', handler);
    return () => ipcRenderer.removeListener('mote:deep-link', handler);
  },
  onExternalFileChanged: (cb) => {
    const handler = (_ev: Electron.IpcRendererEvent, payload: { filePath: string; mtimeMs: number }) => cb(payload);
    ipcRenderer.on('mote:external-file-changed', handler);
    return () => ipcRenderer.removeListener('mote:external-file-changed', handler);
  },
  onVaultSwitched: (cb) => {
    const handler = (_ev: Electron.IpcRendererEvent, payload: { apiBaseUrl: string; apiToken: string; dataDir: string }) => cb(payload);
    ipcRenderer.on('mote:vault-switched', handler);
    return () => ipcRenderer.removeListener('mote:vault-switched', handler);
  },
  onWindowCommand: (cb) => {
    const handler = (_ev: Electron.IpcRendererEvent, cmd: string) => cb(cmd);
    ipcRenderer.on('mote:window-command', handler);
    return () => ipcRenderer.removeListener('mote:window-command', handler);
  },
};

contextBridge.exposeInMainWorld('moteDesktop', bridge);
