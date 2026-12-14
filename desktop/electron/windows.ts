import { app, BrowserWindow, dialog, screen, shell, nativeTheme } from 'electron';
import fs from 'node:fs';
import path from 'node:path';
import { APP_ORIGIN } from './protocol';

const QUICKNOTE_IDLE_RECLAIM_MS = 15_000; // Reclaim hidden QuickNote renderer after 15s idle -> 0 MB RAM

export interface WindowManagerOptions {
  preloadPath: string;
  devServerUrl: string | null;
  iconPath?: string;
  opaqueWindow: boolean;
  hideOnClose: boolean;
}

export class WindowManager {
  private opts: WindowManagerOptions;
  private mainWin: BrowserWindow | null = null;
  private quickNoteWin: BrowserWindow | null = null;
  private quickNoteIdleTimer: NodeJS.Timeout | null = null;
  private pinnedWins = new Map<string, BrowserWindow>();
  private externalWins = new Map<string, { win: BrowserWindow; watcher: fs.FSWatcher | null; dirty: boolean }>();
  private quitting = false;

  constructor(opts: WindowManagerOptions) {
    this.opts = opts;
  }

  setQuitting(val: boolean): void {
    this.quitting = val;
  }

  setHideOnClose(val: boolean): void {
    this.opts.hideOnClose = val;
  }

  setOpaqueWindow(opaque: boolean): void {
    this.opts.opaqueWindow = opaque;
    const bg = this.windowBackgroundColor();
    for (const win of this.allLiveWindows()) {
      if (process.platform === 'darwin') {
        win.setVibrancy(opaque ? null : 'under-window');
      }
      win.setBackgroundColor(bg);
    }
  }

  setDocumentEdited(win: BrowserWindow, edited: boolean): void {
    if (process.platform === 'darwin') {
      try {
        win.setDocumentEdited(edited);
      } catch {
        // ignore
      }
    }
    for (const entry of this.externalWins.values()) {
      if (entry.win === win) {
        entry.dirty = edited;
      }
    }
  }

  confirmCloseDirtyExternalWindows(): boolean {
    for (const [canon, entry] of this.externalWins.entries()) {
      if (entry.win.isDestroyed() || !entry.dirty) continue;
      const choice = dialog.showMessageBoxSync(entry.win, {
        type: 'warning',
        title: 'Unsaved Changes',
        message: `You have unsaved changes in "${path.basename(canon)}".`,
        detail: 'Closing now will discard your edits on disk.',
        buttons: ['Cancel', 'Discard Changes'],
        defaultId: 0,
        cancelId: 0,
        noLink: true,
      });
      if (choice !== 1) return false;
      entry.dirty = false;
    }
    return true;
  }

  openNoteInMain(noteId: string): void {
    const main = this.createOrFocusMain();
    main.webContents.send('mote:deep-link', `mote://note/${encodeURIComponent(noteId)}`);
  }

  getMainWindow(): BrowserWindow | null {
    return this.mainWin && !this.mainWin.isDestroyed() ? this.mainWin : null;
  }

  allLiveWindows(): BrowserWindow[] {
    const out: BrowserWindow[] = [];
    if (this.mainWin && !this.mainWin.isDestroyed()) out.push(this.mainWin);
    if (this.quickNoteWin && !this.quickNoteWin.isDestroyed()) out.push(this.quickNoteWin);
    for (const w of this.pinnedWins.values()) {
      if (!w.isDestroyed()) out.push(w);
    }
    for (const entry of this.externalWins.values()) {
      if (!entry.win.isDestroyed()) out.push(entry.win);
    }
    return out;
  }

  private windowBackgroundColor(): string {
    if (!this.opts.opaqueWindow && process.platform === 'darwin') {
      return '#00000000';
    }
    return nativeTheme.shouldUseDarkColors ? '#141519' : '#f7f8fa';
  }

  private routeUrl(hashPath: string): string {
    const clean = hashPath.startsWith('#') ? hashPath : `#${hashPath}`;
    if (this.opts.devServerUrl) {
      return `${this.opts.devServerUrl.replace(/\/+$/, '')}/${clean}`;
    }
    return `${APP_ORIGIN}/index.html${clean}`;
  }

  private sharedWebPreferences(isPrimary = false): Electron.WebPreferences {
    return {
      preload: this.opts.preloadPath,
      contextIsolation: true,
      nodeIntegration: false,
      sandbox: true,
      spellcheck: false,
      backgroundThrottling: !isPrimary,
      v8CacheOptions: 'code',
    };
  }

  private wireSecurityAndExternalLinks(win: BrowserWindow): void {
    win.webContents.setWindowOpenHandler(({ url }) => {
      if (/^https?:\/\//i.test(url) || /^mailto:/i.test(url)) {
        void shell.openExternal(url);
      }
      return { action: 'deny' };
    });
    win.webContents.on('will-navigate', (event, url) => {
      const allowedPrefix = this.opts.devServerUrl ?? APP_ORIGIN;
      if (!url.startsWith(allowedPrefix)) {
        event.preventDefault();
        if (/^https?:\/\//i.test(url)) {
          void shell.openExternal(url);
        }
      }
    });
  }

  private boundsPath(): string {
    return path.join(app.getPath('userData'), 'window-bounds.json');
  }

  private loadSavedMainBounds(): { x?: number; y?: number; width: number; height: number; maximized?: boolean } {
    const workArea = screen.getPrimaryDisplay().workArea;
    const defW = Math.min(1360, Math.max(960, Math.round(workArea.width * 0.84)));
    const defH = Math.min(880, Math.max(660, Math.round(workArea.height * 0.84)));
    try {
      const raw = fs.readFileSync(this.boundsPath(), 'utf8');
      const parsed = JSON.parse(raw) as { x?: number; y?: number; width?: number; height?: number; maximized?: boolean };
      const w = Math.max(760, Math.min(workArea.width, Number(parsed.width) || defW));
      const h = Math.max(520, Math.min(workArea.height, Number(parsed.height) || defH));
      if (typeof parsed.x === 'number' && typeof parsed.y === 'number') {
        const display = screen.getDisplayMatching({ x: parsed.x, y: parsed.y, width: w, height: h });
        const area = display.workArea;
        const clampedX = Math.max(area.x, Math.min(parsed.x, area.x + area.width - 200));
        const clampedY = Math.max(area.y, Math.min(parsed.y, area.y + area.height - 160));
        return { x: clampedX, y: clampedY, width: w, height: h, maximized: Boolean(parsed.maximized) };
      }
      return { width: w, height: h, maximized: Boolean(parsed.maximized) };
    } catch {
      return { width: defW, height: defH };
    }
  }

  private saveMainBounds(win: BrowserWindow): void {
    if (win.isDestroyed() || win.isMinimized()) return;
    try {
      const maximized = win.isMaximized();
      const b = maximized ? win.getNormalBounds() : win.getBounds();
      fs.writeFileSync(
        this.boundsPath(),
        JSON.stringify({ x: b.x, y: b.y, width: b.width, height: b.height, maximized }),
        'utf8',
      );
    } catch {
      // ignore write failures
    }
  }

  createOrFocusMain(): BrowserWindow {
    if (this.mainWin && !this.mainWin.isDestroyed()) {
      if (this.mainWin.isMinimized()) this.mainWin.restore();
      this.mainWin.show();
      this.mainWin.focus();
      return this.mainWin;
    }

    const saved = this.loadSavedMainBounds();

    const win = new BrowserWindow({
      x: saved.x,
      y: saved.y,
      width: saved.width,
      height: saved.height,
      minWidth: 760,
      minHeight: 520,
      show: false,
      title: 'Mote',
      icon: this.opts.iconPath,
      backgroundColor: this.windowBackgroundColor(),
      ...(process.platform === 'darwin'
        ? {
            titleBarStyle: 'hiddenInset' as const,
            trafficLightPosition: { x: 18, y: 18 },
            vibrancy: this.opts.opaqueWindow ? undefined : ('under-window' as const),
            visualEffectState: 'active' as const,
          }
        : {}),
      webPreferences: this.sharedWebPreferences(true),
    });

    this.mainWin = win;
    this.wireSecurityAndExternalLinks(win);

    let boundsTimer: NodeJS.Timeout | null = null;
    const scheduleSaveBounds = () => {
      if (boundsTimer) clearTimeout(boundsTimer);
      boundsTimer = setTimeout(() => {
        boundsTimer = null;
        this.saveMainBounds(win);
      }, 300);
    };
    win.on('resize', scheduleSaveBounds);
    win.on('move', scheduleSaveBounds);

    win.once('ready-to-show', () => {
      if (saved.maximized) win.maximize();
      win.show();
    });

    win.on('close', (event) => {
      if (boundsTimer) clearTimeout(boundsTimer);
      this.saveMainBounds(win);
      if (!this.quitting && this.opts.hideOnClose && process.platform === 'darwin') {
        event.preventDefault();
        win.hide();
      }
    });

    win.on('closed', () => {
      if (boundsTimer) clearTimeout(boundsTimer);
      this.mainWin = null;
    });

    void win.loadURL(this.routeUrl('/'));
    return win;
  }

  toggleQuickNote(): void {
    if (this.quickNoteWin && !this.quickNoteWin.isDestroyed()) {
      if (this.quickNoteWin.isVisible() && this.quickNoteWin.isFocused()) {
        this.hideQuickNote();
        return;
      }
      this.clearQuickNoteIdleTimer();
      this.centerQuickNote(this.quickNoteWin);
      this.quickNoteWin.show();
      this.quickNoteWin.focus();
      return;
    }

    const win = new BrowserWindow({
      width: 560,
      height: 360,
      minWidth: 420,
      minHeight: 260,
      show: false,
      frame: false,
      resizable: true,
      alwaysOnTop: true,
      skipTaskbar: true,
      fullscreenable: false,
      backgroundColor: this.windowBackgroundColor(),
      ...(process.platform === 'darwin'
        ? {
            vibrancy: this.opts.opaqueWindow ? undefined : ('popover' as const),
            visualEffectState: 'active' as const,
          }
        : {}),
      webPreferences: this.sharedWebPreferences(),
    });

    this.quickNoteWin = win;
    this.wireSecurityAndExternalLinks(win);
    this.centerQuickNote(win);

    win.once('ready-to-show', () => {
      win.show();
      win.focus();
    });

    win.on('blur', () => {
      if (!win.isDestroyed() && win.isVisible()) {
        this.hideQuickNote();
      }
    });

    win.on('closed', () => {
      this.clearQuickNoteIdleTimer();
      this.quickNoteWin = null;
    });

    void win.loadURL(this.routeUrl('/quicknote'));
  }

  hideQuickNote(): void {
    if (!this.quickNoteWin || this.quickNoteWin.isDestroyed()) return;
    this.quickNoteWin.hide();
    this.clearQuickNoteIdleTimer();
    this.quickNoteIdleTimer = setTimeout(() => {
      if (this.quickNoteWin && !this.quickNoteWin.isDestroyed() && !this.quickNoteWin.isVisible()) {
        this.quickNoteWin.destroy();
        this.quickNoteWin = null;
      }
    }, QUICKNOTE_IDLE_RECLAIM_MS);
  }

  private clearQuickNoteIdleTimer(): void {
    if (this.quickNoteIdleTimer) {
      clearTimeout(this.quickNoteIdleTimer);
      this.quickNoteIdleTimer = null;
    }
  }

  private centerQuickNote(win: BrowserWindow): void {
    const cursorPt = screen.getCursorScreenPoint();
    const display = screen.getDisplayNearestPoint(cursorPt);
    const { x, y, width, height } = display.workArea;
    const [w, h] = win.getSize();
    win.setPosition(
      Math.round(x + (width - w) / 2),
      Math.round(y + Math.max(48, (height - h) * 0.24)),
      false,
    );
  }

  openPinnedNote(noteId: string): BrowserWindow {
    const existing = this.pinnedWins.get(noteId);
    if (existing && !existing.isDestroyed()) {
      existing.show();
      existing.focus();
      return existing;
    }

    const slot = this.pinnedWins.size;
    const workArea = screen.getPrimaryDisplay().workArea;
    const w = 440;
    const h = 560;
    const x = Math.max(workArea.x + 24, workArea.x + workArea.width - w - 28 - slot * 26);
    const y = Math.min(workArea.y + workArea.height - h - 24, workArea.y + 44 + slot * 28);

    const win = new BrowserWindow({
      width: w,
      height: h,
      minWidth: 320,
      minHeight: 280,
      x,
      y,
      show: false,
      alwaysOnTop: true,
      backgroundColor: this.windowBackgroundColor(),
      ...(process.platform === 'darwin'
        ? {
            titleBarStyle: 'hiddenInset' as const,
            trafficLightPosition: { x: 14, y: 14 },
            vibrancy: this.opts.opaqueWindow ? undefined : ('under-window' as const),
            visualEffectState: 'active' as const,
          }
        : {}),
      webPreferences: this.sharedWebPreferences(),
    });

    this.pinnedWins.set(noteId, win);
    this.wireSecurityAndExternalLinks(win);

    win.once('ready-to-show', () => win.show());
    win.on('closed', () => {
      this.pinnedWins.delete(noteId);
    });

    void win.loadURL(this.routeUrl(`/pinned/${encodeURIComponent(noteId)}`));
    return win;
  }

  closePinnedNote(noteId: string): void {
    const existing = this.pinnedWins.get(noteId);
    if (existing && !existing.isDestroyed()) {
      existing.close();
    }
  }

  openExternalMarkdown(absPath: string): BrowserWindow {
    const canon = path.resolve(absPath);
    const existing = this.externalWins.get(canon);
    if (existing && !existing.win.isDestroyed()) {
      existing.win.show();
      existing.win.focus();
      return existing.win;
    }

    const slot = this.externalWins.size;
    const win = new BrowserWindow({
      width: 820,
      height: 680,
      minWidth: 540,
      minHeight: 400,
      x: 120 + slot * 28,
      y: 80 + slot * 28,
      show: false,
      title: path.basename(canon),
      backgroundColor: this.windowBackgroundColor(),
      ...(process.platform === 'darwin'
        ? {
            titleBarStyle: 'hiddenInset' as const,
            trafficLightPosition: { x: 16, y: 16 },
            vibrancy: this.opts.opaqueWindow ? undefined : ('under-window' as const),
            visualEffectState: 'active' as const,
          }
        : {}),
      webPreferences: this.sharedWebPreferences(),
    });

    let watcher: fs.FSWatcher | null = null;
    try {
      let debounce: NodeJS.Timeout | null = null;
      watcher = fs.watch(canon, () => {
        if (debounce) clearTimeout(debounce);
        debounce = setTimeout(() => {
          if (win.isDestroyed()) return;
          try {
            const st = fs.statSync(canon);
            win.webContents.send('mote:external-file-changed', {
              filePath: canon,
              mtimeMs: st.mtimeMs,
            });
          } catch {
            // file may be temporarily replaced atomically
          }
        }, 160);
      });
    } catch {
      watcher = null;
    }

    this.externalWins.set(canon, { win, watcher, dirty: false });
    this.wireSecurityAndExternalLinks(win);
    if (process.platform === 'darwin') {
      try {
        win.setRepresentedFilename(canon);
      } catch {
        // ignore
      }
    }

    win.once('ready-to-show', () => win.show());
    win.on('close', (event) => {
      const entry = this.externalWins.get(canon);
      if (entry?.dirty) {
        const choice = dialog.showMessageBoxSync(win, {
          type: 'warning',
          title: 'Unsaved Changes',
          message: `You have unsaved changes in "${path.basename(canon)}".`,
          detail: 'Closing now will discard your edits on disk.',
          buttons: ['Cancel', 'Discard Changes'],
          defaultId: 0,
          cancelId: 0,
          noLink: true,
        });
        if (choice !== 1) {
          event.preventDefault();
          return;
        }
        entry.dirty = false;
      }
    });
    win.on('closed', () => {
      const entry = this.externalWins.get(canon);
      entry?.watcher?.close();
      this.externalWins.delete(canon);
    });

    void win.loadURL(this.routeUrl(`/external?path=${encodeURIComponent(canon)}`));
    return win;
  }

  broadcast(channel: string, payload: unknown): void {
    for (const win of this.allLiveWindows()) {
      win.webContents.send(channel, payload);
    }
  }

  destroyAllSecondary(): void {
    this.clearQuickNoteIdleTimer();
    if (this.quickNoteWin && !this.quickNoteWin.isDestroyed()) {
      this.quickNoteWin.destroy();
      this.quickNoteWin = null;
    }
    for (const w of this.pinnedWins.values()) {
      if (!w.isDestroyed()) w.destroy();
    }
    this.pinnedWins.clear();
    for (const entry of this.externalWins.values()) {
      entry.watcher?.close();
      if (!entry.win.isDestroyed()) entry.win.destroy();
    }
    this.externalWins.clear();
  }
}
