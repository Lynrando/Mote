import React, { useEffect, useMemo, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  ArrowDownToLine,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Cloud,
  Database,
  Download,
  ExternalLink,
  FileText,
  FolderOpen,
  FolderUp,
  KeyRound,
  Keyboard,
  Lock,
  LockOpen,
  Palette,
  RefreshCw,
  RotateCcw,
  Trash2,
  Upload,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft } from '../components/TopbarSlot';
import type { SyncStatus, UpdateStatus } from '../types/mote';
import { formatRelativeTime } from '../utils/format';

type Tab = 'appearance' | 'workspace' | 'sync' | 'shortcuts' | 'trash' | 'data' | 'about';

export default function SettingsView({
  initialTab = 'appearance',
  useGlobalTopbar = false,
}: {
  initialTab?: Tab;
  useGlobalTopbar?: boolean;
}) {
  const {
    api,
    workspace,
    prefs,
    desktopSettings,
    vaults,
    dataDir,
    version,
    updatePrefs,
    updateDesktopSettings,
    switchVault,
    refreshWorkspace,
    navigate,
    pushToast,
  } = useWorkspace();

  const [tab, setTab] = useState<Tab>(initialTab);
  const [syncStatus, setSyncStatus] = useState<SyncStatus | null>(null);
  const [syncDirDraft, setSyncDirDraft] = useState('');
  const [passphraseDraft, setPassphraseDraft] = useState('');
  const [confirmPassphraseDraft, setConfirmPassphraseDraft] = useState('');
  const [unlockKind, setUnlockKind] = useState<'passphrase' | 'recovery_key'>('passphrase');
  const [pendingRecoveryKey, setPendingRecoveryKey] = useState('');
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [confirmPermanentItem, setConfirmPermanentItem] = useState<{
    kind: 'note' | 'folder' | 'collection' | 'whiteboard';
    id: string;
    label: string;
  } | null>(null);
  const [recordingHotkey, setRecordingHotkey] = useState(false);

  // Sync passphrase rotation & GC state
  const [showPassphraseChange, setShowPassphraseChange] = useState(false);
  const [newPassphrase, setNewPassphrase] = useState('');
  const [confirmNewPassphrase, setConfirmNewPassphrase] = useState('');
  const [rotateRecovery, setRotateRecovery] = useState(false);
  const [syncBusy, setSyncBusy] = useState(false);

  // Markdown import busy state
  const [importingMd, setImportingMd] = useState(false);

  // Software updater state
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [showReleaseNotes, setShowReleaseNotes] = useState(false);

  useEffect(() => {
    void api
      .getSyncStatus()
      .then((st) => {
        setSyncStatus(st);
        setSyncDirDraft(st.sync_dir || '');
        if (st.recovery_key) setPendingRecoveryKey(st.recovery_key);
      })
      .catch(() => {});
  }, [api]);

  useEffect(() => {
    if (tab !== 'about') return;
    void api
      .getUpdateStatus()
      .then((st) => setUpdateStatus(st))
      .catch(() => {});
  }, [api, tab]);

  // Poll download progress while an update is downloading
  useEffect(() => {
    if (updateStatus?.state !== 'downloading') return;
    const timer = window.setInterval(() => {
      void api
        .getUpdateStatus()
        .then((st) => setUpdateStatus(st))
        .catch(() => {});
    }, 600);
    return () => window.clearInterval(timer);
  }, [api, updateStatus?.state]);

  const conflictNotes = useMemo(
    () =>
      (workspace?.notes || []).filter(
        (n) => !n.deleted_at && /\bconflict\b/i.test(n.title || ''),
      ),
    [workspace?.notes],
  );

  const importMarkdownFileList = async (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return;
    setImportingMd(true);
    try {
      const files: Array<{ path: string; content: string }> = [];
      for (const file of Array.from(fileList)) {
        if (!/\.(md|markdown|txt)$/i.test(file.name)) continue;
        const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name;
        const content = await file.text();
        files.push({ path: rel, content });
      }
      if (files.length === 0) {
        pushToast({ kind: 'info', message: 'No Markdown (.md / .markdown / .txt) files selected' });
        return;
      }
      const res = await api.importMarkdown(files);
      await refreshWorkspace();
      const parts = [`Imported ${res.notes_created} note${res.notes_created === 1 ? '' : 's'}`];
      if (res.folders_created > 0) parts.push(`${res.folders_created} folder${res.folders_created === 1 ? '' : 's'}`);
      if (res.links_resolved > 0) parts.push(`${res.links_resolved} link${res.links_resolved === 1 ? '' : 's'} resolved`);
      pushToast({ kind: 'success', message: parts.join(' · ') });
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    } finally {
      setImportingMd(false);
    }
  };

  // Global hotkey recorder (require at least one modifier key)
  useEffect(() => {
    if (!recordingHotkey) return;
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      if (e.key === 'Escape') {
        setRecordingHotkey(false);
        return;
      }
      if (['Meta', 'Control', 'Alt', 'Shift'].includes(e.key)) return;
      const parts: string[] = [];
      if (e.metaKey || e.ctrlKey) parts.push('CommandOrControl');
      if (e.altKey) parts.push('Alt');
      if (e.shiftKey) parts.push('Shift');
      if (parts.length === 0) {
        pushToast({ kind: 'info', message: 'Include a modifier key (⌘ / Ctrl / Alt) for global shortcuts' });
        return;
      }
      const key = e.key === ' ' ? 'Space' : e.key.length === 1 ? e.key.toUpperCase() : e.key;
      parts.push(key);
      const combo = parts.join('+');
      setRecordingHotkey(false);
      void updateDesktopSettings({ quicknote_hotkey: combo });
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [pushToast, recordingHotkey, updateDesktopSettings]);

  const trashedNotes = (workspace?.notes || []).filter((n) => n.deleted_at && !n.effective_hidden);
  const trashedFolders = (workspace?.folders || []).filter((f) => f.deleted_at && !f.effective_hidden);
  const trashedCollections = (workspace?.databases || []).filter((d) => d.deleted_at && !d.hidden_at);
  const trashedBoards = (() => {
    const seen = new Set<string>();
    const out = [];
    for (const w of [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])]) {
      if (!w.deleted_at || w.hidden_at || seen.has(w.id)) continue;
      seen.add(w.id);
      out.push(w);
    }
    return out;
  })();
  const trashTotal = trashedNotes.length + trashedFolders.length + trashedCollections.length + trashedBoards.length;

  const navItems: Array<[Tab, string, React.ComponentType<{ className?: string }>]> = [
    ['appearance', 'Appearance', Palette],
    ['workspace', 'Vaults', FolderOpen],
    ['sync', 'Encrypted Sync', Cloud],
    ['shortcuts', 'Shortcuts', Keyboard],
    ['trash', `Trash (${trashTotal})`, Trash2],
    ['data', 'Backup & Import', Database],
    ['about', 'About', Activity],
  ];

  return (
    <div data-mote-scroll="primary" className={`h-full overflow-y-auto px-6 pb-20 md:px-10 ${useGlobalTopbar ? 'pt-[72px]' : 'pt-5'}`}>
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[13px] text-[var(--mote-muted)]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="hover:text-[var(--mote-fg)] cursor-pointer"
          >
            Workspace
          </button>
          <ChevronRight className="h-3 w-3 opacity-50" />
          <span className="font-semibold text-[var(--mote-fg)]">Settings</span>
          <ChevronRight className="h-3 w-3 opacity-50" />
          <span className="capitalize">{navItems.find(([id]) => id === tab)?.[1] || tab}</span>
        </div>
      </TopbarLeft>
      <div className="mx-auto max-w-4xl">
        <div className="mb-6 flex items-center gap-2">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ChevronLeft className="h-3.5 w-3.5" />
            Back
          </button>
          <h1 className="text-2xl font-bold tracking-tight">Settings</h1>
        </div>

        <div className="grid grid-cols-1 gap-5 md:grid-cols-[200px_1fr]">
          {/* Responsive Tab Nav: compact horizontal scroll pill bar on narrow windows, sidebar nav on md+ */}
          <nav className="flex gap-1 overflow-x-auto pb-1 md:block md:space-y-1 md:overflow-visible md:pb-0">
            {navItems.map(([id, label, Icon]) => (
              <button
                key={id}
                type="button"
                onClick={() => setTab(id)}
                className={`flex shrink-0 items-center gap-2 rounded-xl px-3 py-2 text-left text-xs font-medium cursor-pointer md:w-full ${
                  tab === id
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-zinc-500/8 hover:text-[var(--mote-fg)]'
                }`}
              >
                <Icon className="h-4 w-4 shrink-0" />
                <span className="whitespace-nowrap">{label}</span>
              </button>
            ))}
          </nav>

          {/* Right Pane */}
          <div className="mote-card rounded-[22px] p-6 space-y-6">
            {tab === 'appearance' && (
              <>
                <div>
                  <h2 className="text-sm font-semibold">Theme</h2>
                  <div className="mt-3 grid grid-cols-3 gap-3">
                    {(
                      [
                        ['system', 'System', 'bg-gradient-to-br from-white via-zinc-200 to-zinc-900'],
                        ['light', 'Light', 'bg-gradient-to-br from-white to-slate-100'],
                        ['dark', 'Dark', 'bg-gradient-to-br from-slate-900 to-zinc-950'],
                      ] as const
                    ).map(([mode, label, previewCls]) => (
                      <button
                        key={mode}
                        type="button"
                        onClick={() => void updatePrefs({ theme_mode: mode })}
                        className={`rounded-xl border p-2.5 text-left transition-all cursor-pointer ${
                          prefs.theme_mode === mode
                            ? 'border-[var(--mote-accent)] ring-2 ring-[var(--mote-accent)]/25'
                            : 'border-[var(--mote-border)] hover:border-[var(--mote-border-strong)]'
                        }`}
                      >
                        <div className={`h-12 w-full rounded-lg border border-black/10 ${previewCls}`} />
                        <div className="mt-2 text-xs font-medium">{label}</div>
                      </button>
                    ))}
                  </div>
                </div>

                <div>
                  <h2 className="text-sm font-semibold">Default Page Width</h2>
                  <div className="mt-2.5 grid grid-cols-3 gap-2.5 text-xs">
                    {(['standard', 'wide', 'full'] as const).map((w) => (
                      <button
                        key={w}
                        type="button"
                        onClick={() => void updatePrefs({ page_width: w })}
                        className={`rounded-xl border p-3 text-center capitalize cursor-pointer ${
                          prefs.page_width === w
                            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium'
                            : 'border-[var(--mote-border)]'
                        }`}
                      >
                        <div className="mx-auto mb-2 flex h-5 items-center justify-center rounded bg-zinc-500/12 px-2">
                          <div
                            className={`h-2 rounded-full bg-current opacity-60 ${
                              w === 'standard' ? 'w-1/2' : w === 'wide' ? 'w-3/4' : 'w-full'
                            }`}
                          />
                        </div>
                        {w}
                      </button>
                    ))}
                  </div>
                </div>

                <div>
                  <h2 className="text-sm font-semibold">Text Size</h2>
                  <div className="mt-2.5 flex gap-2 text-xs">
                    {(['small', 'default', 'large'] as const).map((sz) => (
                      <button
                        key={sz}
                        type="button"
                        onClick={() => void updatePrefs({ ui_font_scale: sz })}
                        className={`flex-1 rounded-xl border py-2 capitalize cursor-pointer ${
                          prefs.ui_font_scale === sz
                            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)] font-medium'
                            : 'border-[var(--mote-border)]'
                        }`}
                      >
                        {sz}
                      </button>
                    ))}
                  </div>
                </div>

                <label className="flex items-center justify-between border-t border-[var(--mote-border)] pt-4 text-xs cursor-pointer">
                  <div>
                    <div className="font-semibold">Reduce transparency</div>
                    <div className="text-[var(--mote-muted)]">Use opaque high-contrast surfaces</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={Boolean(prefs.opaque_window)}
                    onChange={(e) => void updatePrefs({ opaque_window: e.target.checked })}
                    className="h-4 w-4 accent-[var(--mote-accent)]"
                  />
                </label>

                <label className="flex items-center justify-between text-xs cursor-pointer">
                  <div>
                    <div className="font-semibold">Keep running in background on close</div>
                    <div className="text-[var(--mote-muted)]">Keep global Quick Note instant on macOS</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={Boolean(desktopSettings.hide_on_close)}
                    onChange={(e) => void updateDesktopSettings({ hide_on_close: e.target.checked })}
                    className="h-4 w-4 accent-[var(--mote-accent)]"
                  />
                </label>

                <label className="flex items-center justify-between text-xs cursor-pointer">
                  <div>
                    <div className="font-semibold">Show Hidden Space in sidebar</div>
                    <div className="text-[var(--mote-muted)]">Always accessible via shortcut even when hidden from sidebar</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={Boolean(desktopSettings.show_hidden_in_sidebar)}
                    onChange={(e) => void updateDesktopSettings({ show_hidden_in_sidebar: e.target.checked })}
                    className="h-4 w-4 accent-[var(--mote-accent)]"
                  />
                </label>

                <label className="flex items-center justify-between text-xs cursor-pointer">
                  <div>
                    <div className="font-semibold">Offline spellcheck</div>
                    <div className="text-[var(--mote-muted)]">Underline spelling errors and show suggestions on right-click</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={Boolean(desktopSettings.spellcheck)}
                    onChange={(e) => void updateDesktopSettings({ spellcheck: e.target.checked })}
                    className="h-4 w-4 accent-[var(--mote-accent)]"
                  />
                </label>

                <label className="flex items-center justify-between text-xs cursor-pointer">
                  <div>
                    <div className="font-semibold">Backspace at start of note focuses title</div>
                    <div className="text-[var(--mote-muted)]">Move cursor to the title when pressing Backspace at the top of a note</div>
                  </div>
                  <input
                    type="checkbox"
                    checked={prefs.backspace_to_title !== false}
                    onChange={(e) => void updatePrefs({ backspace_to_title: e.target.checked })}
                    className="h-4 w-4 accent-[var(--mote-accent)]"
                  />
                </label>
              </>
            )}

            {tab === 'workspace' && (
              <div className="space-y-4">
                <div>
                  <h2 className="text-sm font-semibold">Active Vault</h2>
                  <div className="mt-2 flex items-center justify-between gap-3 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3.5 py-2.5 text-xs">
                    <span className="truncate font-mono">{dataDir || '~/.mote'}</span>
                    <button
                      type="button"
                      onClick={async () => {
                        const chosen = await window.moteDesktop?.pickFolder('Choose Mote Vault Folder', dataDir);
                        if (chosen) await switchVault(chosen);
                      }}
                      className="shrink-0 rounded-lg bg-[var(--mote-accent)] px-3 py-1 font-medium text-white cursor-pointer"
                    >
                      Switch Folder…
                    </button>
                  </div>
                </div>

                {vaults && vaults.recent.length > 0 && (
                  <div>
                    <h3 className="text-xs font-semibold uppercase tracking-wider text-[var(--mote-muted)]">Recent Vaults</h3>
                    <div className="mt-2 space-y-1.5">
                      {vaults.recent.map((v) => (
                        <button
                          key={v.path}
                          type="button"
                          onClick={() => void switchVault(v.path)}
                          className="flex w-full items-center justify-between rounded-xl border border-[var(--mote-border)] px-3 py-2 text-left text-xs hover:border-[var(--mote-accent)] cursor-pointer"
                        >
                          <div>
                            <div className="font-medium">{v.name}</div>
                            <div className="font-mono text-[11px] text-[var(--mote-muted)]">{v.path}</div>
                          </div>
                          {v.path === dataDir && (
                            <span className="rounded-full bg-[var(--mote-accent-soft)] px-2 py-0.5 text-[10px] text-[var(--mote-accent)]">
                              Active
                            </span>
                          )}
                        </button>
                      ))}
                    </div>
                  </div>
                )}
              </div>
            )}

            {tab === 'sync' && (
              <div className="space-y-4 text-xs">
                <div className="flex items-center justify-between">
                  <div>
                    <h2 className="text-sm font-semibold">End-to-End Encrypted Cloud Folder Sync</h2>
                    <p className="mt-0.5 text-[var(--mote-muted)]">XChaCha20-Poly1305 + Argon2id across iCloud, Google Drive, Dropbox, or Syncthing.</p>
                  </div>
                  {syncStatus?.enabled && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-medium text-emerald-600 dark:text-emerald-400">
                      {syncStatus.locked ? <Lock className="h-3 w-3" /> : <LockOpen className="h-3 w-3" />}
                      {syncStatus.locked ? 'Locked' : 'Active'}
                    </span>
                  )}
                </div>

                {/* One-time Recovery Key Banner */}
                {pendingRecoveryKey && (
                  <div className="space-y-2 rounded-xl border border-amber-500/40 bg-amber-500/10 p-3.5">
                    <div className="font-semibold text-amber-700 dark:text-amber-300">
                      Save Your Recovery Key Now (Shown Once)
                    </div>
                    <p className="text-[11px] text-[var(--mote-muted)]">
                      If you forget your sync passphrase, this recovery key is the only way to unlock your encrypted sync folder.
                    </p>
                    <div className="select-all rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 font-mono text-xs">
                      {pendingRecoveryKey}
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <button
                        type="button"
                        onClick={async () => {
                          await navigator.clipboard.writeText(pendingRecoveryKey);
                          pushToast({ kind: 'success', message: 'Recovery key copied' });
                        }}
                        className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-1 cursor-pointer"
                      >
                        Copy
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          const saved = await window.moteDesktop?.saveFile({
                            title: 'Save Mote Recovery Key',
                            defaultPath: 'mote-recovery-key.txt',
                            content: `Mote Sync Recovery Key\n\n${pendingRecoveryKey}\n`,
                            filters: [{ name: 'Text File', extensions: ['txt'] }],
                          });
                          if (saved) pushToast({ kind: 'success', message: 'Recovery key saved' });
                        }}
                        className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-1 cursor-pointer"
                      >
                        Save File…
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          try {
                            const resp = await api.ackSyncRecovery();
                            setSyncStatus(resp.status);
                            setPendingRecoveryKey('');
                            pushToast({ kind: 'success', message: 'Recovery key acknowledged' });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className="rounded-lg bg-[var(--mote-accent)] px-3 py-1 font-medium text-white cursor-pointer"
                      >
                        I&apos;ve Saved It
                      </button>
                    </div>
                  </div>
                )}

                {syncStatus?.last_error && (
                  <div className="rounded-xl border border-red-500/35 bg-red-500/10 px-3 py-2 text-red-600 dark:text-red-400">
                    {syncStatus.last_error}
                  </div>
                )}

                <div className="space-y-2.5">
                  <div className="flex gap-2">
                    <input
                      value={syncDirDraft}
                      onChange={(e) => setSyncDirDraft(e.target.value)}
                      placeholder="Select a cloud-synced folder…"
                      className="flex-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 font-mono outline-none"
                    />
                    <button
                      type="button"
                      onClick={async () => {
                        const chosen = await window.moteDesktop?.pickFolder('Choose Sync Folder');
                        if (chosen) setSyncDirDraft(chosen);
                      }}
                      className="rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                    >
                      Browse…
                    </button>
                    {syncDirDraft && window.moteDesktop && (
                      <button
                        type="button"
                        onClick={() => void window.moteDesktop?.showItemInFolder(syncDirDraft)}
                        className="rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                      >
                        Reveal
                      </button>
                    )}
                  </div>

                  {syncStatus?.enabled && syncStatus.locked ? (
                    <div className="space-y-2">
                      <div className="flex gap-2">
                        <button
                          type="button"
                          onClick={() => setUnlockKind('passphrase')}
                          className={`rounded-lg border px-2.5 py-1 cursor-pointer ${
                            unlockKind === 'passphrase' ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'border-[var(--mote-border)]'
                          }`}
                        >
                          Passphrase
                        </button>
                        <button
                          type="button"
                          onClick={() => setUnlockKind('recovery_key')}
                          className={`rounded-lg border px-2.5 py-1 cursor-pointer ${
                            unlockKind === 'recovery_key' ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]' : 'border-[var(--mote-border)]'
                          }`}
                        >
                          Recovery Key
                        </button>
                      </div>
                      <input
                        type="password"
                        value={passphraseDraft}
                        onChange={(e) => setPassphraseDraft(e.target.value)}
                        placeholder={unlockKind === 'recovery_key' ? 'Enter recovery key…' : 'Enter sync passphrase…'}
                        className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                      />
                    </div>
                  ) : (
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      <input
                        type="password"
                        value={passphraseDraft}
                        onChange={(e) => setPassphraseDraft(e.target.value)}
                        placeholder="Encryption passphrase (min 8 chars)"
                        className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                      />
                      <input
                        type="password"
                        value={confirmPassphraseDraft}
                        onChange={(e) => setConfirmPassphraseDraft(e.target.value)}
                        placeholder="Confirm passphrase"
                        className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                      />
                    </div>
                  )}

                  <div className="flex flex-wrap gap-2">
                    {!(syncStatus?.enabled && syncStatus.locked) && (
                      <button
                        type="button"
                        onClick={async () => {
                          if (!syncDirDraft.trim()) {
                            pushToast({ kind: 'error', message: 'Choose a sync folder first' });
                            return;
                          }
                          if (passphraseDraft) {
                            if (passphraseDraft.length < 8) {
                              pushToast({ kind: 'error', message: 'Passphrase must be at least 8 characters' });
                              return;
                            }
                            if (confirmPassphraseDraft && passphraseDraft !== confirmPassphraseDraft) {
                              pushToast({ kind: 'error', message: 'Passphrases do not match' });
                              return;
                            }
                          }
                          try {
                            const resp = await api.putSyncConfig({
                              enabled: true,
                              sync_dir: syncDirDraft,
                              passphrase: passphraseDraft || undefined,
                            });
                            setSyncStatus(resp.status);
                            if (resp.recovery_key) setPendingRecoveryKey(resp.recovery_key);
                            setPassphraseDraft('');
                            setConfirmPassphraseDraft('');
                            pushToast({ kind: 'success', message: 'Encrypted sync enabled' });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className="rounded-xl bg-[var(--mote-accent)] px-3.5 py-2 font-medium text-white cursor-pointer"
                      >
                        Enable / Update Sync
                      </button>
                    )}

                    {syncStatus?.enabled && (
                      <>
                        {syncStatus.locked ? (
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                const resp = await api.syncUnlock(passphraseDraft, unlockKind);
                                setSyncStatus(resp.status);
                                if (resp.recovery_key) setPendingRecoveryKey(resp.recovery_key);
                                setPassphraseDraft('');
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: 'Sync unlocked' });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="rounded-xl bg-[var(--mote-accent)] px-3.5 py-2 font-medium text-white cursor-pointer"
                          >
                            Unlock Sync
                          </button>
                        ) : (
                          <>
                            <button
                              type="button"
                              onClick={async () => {
                                try {
                                  await api.syncNow();
                                  const st = await api.getSyncStatus();
                                  setSyncStatus(st);
                                  await refreshWorkspace();
                                  pushToast({ kind: 'success', message: 'Sync completed' });
                                } catch (err) {
                                  pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                                }
                              }}
                              className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                            >
                              <RefreshCw className="h-3.5 w-3.5" />
                              Sync Now
                            </button>
                            <button
                              type="button"
                              onClick={async () => {
                                try {
                                  const resp = await api.syncLock();
                                  setSyncStatus(resp.status);
                                  pushToast({ kind: 'info', message: 'Sync locked' });
                                } catch (err) {
                                  pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                                }
                              }}
                              className="rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                            >
                              Lock
                            </button>
                          </>
                        )}
                        <button
                          type="button"
                          onClick={async () => {
                            try {
                              const resp = await api.putSyncConfig({ enabled: false, sync_dir: '' });
                              setSyncStatus(resp.status);
                              setSyncDirDraft('');
                              setPendingRecoveryKey('');
                              pushToast({ kind: 'info', message: 'Sync disconnected' });
                            } catch (err) {
                              pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                            }
                          }}
                          className="rounded-xl border border-red-500/30 px-3 py-2 text-red-600 dark:text-red-400 cursor-pointer"
                        >
                          Disconnect
                        </button>
                      </>
                    )}
                  </div>
                </div>

                {/* Sync metadata, GC & Passphrase Rotation */}
                {syncStatus?.enabled && (
                  <div className="space-y-3 border-t border-[var(--mote-border)] pt-4">
                    <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3.5 py-2.5 text-[11px] text-[var(--mote-muted)]">
                      <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
                        <span>
                          Last sync:{' '}
                          <strong className="text-[var(--mote-fg)]">
                            {syncStatus.last_sync_at ? formatRelativeTime(syncStatus.last_sync_at) : 'Never'}
                          </strong>
                        </span>
                        {typeof syncStatus.pending_ops === 'number' && (
                          <span>
                            Pending ops: <strong className="text-[var(--mote-fg)]">{syncStatus.pending_ops}</strong>
                          </span>
                        )}
                        {syncStatus.device_id && (
                          <span className="font-mono">Device: {syncStatus.device_id.slice(0, 8)}</span>
                        )}
                      </div>
                      {!syncStatus.locked && (
                        <button
                          type="button"
                          disabled={syncBusy}
                          onClick={async () => {
                            setSyncBusy(true);
                            try {
                              await api.syncGC(false);
                              const st = await api.getSyncStatus();
                              setSyncStatus(st);
                              pushToast({ kind: 'success', message: 'Sync history compacted (GC complete)' });
                            } catch (err) {
                              pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                            } finally {
                              setSyncBusy(false);
                            }
                          }}
                          className="rounded-lg border border-[var(--mote-border)] px-2.5 py-1 text-[var(--mote-fg)] hover:border-[var(--mote-accent)] disabled:opacity-50 cursor-pointer"
                        >
                          Compact / GC
                        </button>
                      )}
                    </div>

                    {!syncStatus.locked && (
                      <div className="rounded-xl border border-[var(--mote-border)] p-3">
                        <button
                          type="button"
                          onClick={() => setShowPassphraseChange((v) => !v)}
                          className="flex w-full items-center justify-between text-left font-medium cursor-pointer"
                        >
                          <span className="inline-flex items-center gap-1.5">
                            <KeyRound className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                            Change Passphrase / Rotate Recovery Key
                          </span>
                          {showPassphraseChange ? (
                            <ChevronDown className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                          ) : (
                            <ChevronRight className="h-3.5 w-3.5 text-[var(--mote-muted)]" />
                          )}
                        </button>
                        {showPassphraseChange && (
                          <div className="mt-3 space-y-2.5">
                            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                              <input
                                type="password"
                                value={newPassphrase}
                                onChange={(e) => setNewPassphrase(e.target.value)}
                                placeholder="New passphrase (min 8 chars)"
                                className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                              />
                              <input
                                type="password"
                                value={confirmNewPassphrase}
                                onChange={(e) => setConfirmNewPassphrase(e.target.value)}
                                placeholder="Confirm new passphrase"
                                className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                              />
                            </div>
                            <label className="flex items-center gap-2 text-[11px] text-[var(--mote-muted)] cursor-pointer">
                              <input
                                type="checkbox"
                                checked={rotateRecovery}
                                onChange={(e) => setRotateRecovery(e.target.checked)}
                                className="h-3.5 w-3.5 accent-[var(--mote-accent)]"
                              />
                              Also generate a new recovery key (invalidates the previous recovery key)
                            </label>
                            <div className="flex gap-2">
                              <button
                                type="button"
                                disabled={syncBusy}
                                onClick={async () => {
                                  if (newPassphrase.length < 8) {
                                    pushToast({ kind: 'error', message: 'New passphrase must be at least 8 characters' });
                                    return;
                                  }
                                  if (newPassphrase !== confirmNewPassphrase) {
                                    pushToast({ kind: 'error', message: 'New passphrases do not match' });
                                    return;
                                  }
                                  setSyncBusy(true);
                                  try {
                                    const resp = await api.changeSyncPassphrase(newPassphrase, rotateRecovery);
                                    setSyncStatus(resp.status);
                                    if (resp.recovery_key) setPendingRecoveryKey(resp.recovery_key);
                                    setNewPassphrase('');
                                    setConfirmNewPassphrase('');
                                    setRotateRecovery(false);
                                    setShowPassphraseChange(false);
                                    pushToast({
                                      kind: 'success',
                                      message: resp.recovery_key
                                        ? 'Passphrase updated and recovery key rotated — save it above'
                                        : 'Sync passphrase updated',
                                    });
                                  } catch (err) {
                                    pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                                  } finally {
                                    setSyncBusy(false);
                                  }
                                }}
                                className="rounded-lg bg-[var(--mote-accent)] px-3 py-1.5 font-medium text-white disabled:opacity-50 cursor-pointer"
                              >
                                Update Passphrase
                              </button>
                              <button
                                type="button"
                                onClick={() => {
                                  setShowPassphraseChange(false);
                                  setNewPassphrase('');
                                  setConfirmNewPassphrase('');
                                }}
                                className="rounded-lg border border-[var(--mote-border)] px-3 py-1.5 cursor-pointer"
                              >
                                Cancel
                              </button>
                            </div>
                          </div>
                        )}
                      </div>
                    )}

                    {/* Recent Conflict Copies */}
                    {conflictNotes.length > 0 && (
                      <div className="space-y-1.5 rounded-xl border border-amber-500/35 bg-amber-500/8 p-3">
                        <div className="flex items-center gap-1.5 font-semibold text-amber-700 dark:text-amber-300">
                          <AlertTriangle className="h-3.5 w-3.5" />
                          Recent Conflict Copies ({conflictNotes.length})
                        </div>
                        <div className="space-y-1">
                          {conflictNotes.slice(0, 6).map((n) => (
                            <button
                              key={n.id}
                              type="button"
                              onClick={() => navigate({ kind: 'note', noteId: n.id })}
                              className="flex w-full items-center justify-between rounded-lg px-2 py-1 text-left hover:bg-amber-500/12 cursor-pointer"
                            >
                              <span className="truncate font-medium">{n.title}</span>
                              <span className="shrink-0 text-[10px] text-[var(--mote-muted)]">
                                {formatRelativeTime(n.updated_at)}
                              </span>
                            </button>
                          ))}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            )}

            {tab === 'shortcuts' && (
              <div className="space-y-4 text-xs">
                <div className="flex items-center justify-between">
                  <div>
                    <div className="text-sm font-semibold">Global Quick Note Hotkey</div>
                    <div className="text-[var(--mote-muted)]">Capture ideas from any application</div>
                  </div>
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={() => setRecordingHotkey(true)}
                      className={`min-w-28 rounded-xl border px-3 py-1.5 font-mono font-medium cursor-pointer ${
                        recordingHotkey
                          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                          : 'border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)]'
                      }`}
                    >
                      {recordingHotkey ? 'Press keys…' : desktopSettings.quicknote_hotkey || 'Disabled'}
                    </button>
                    {desktopSettings.quicknote_hotkey && (
                      <button
                        type="button"
                        onClick={() => void updateDesktopSettings({ quicknote_hotkey: '' })}
                        className="text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                      >
                        Clear
                      </button>
                    )}
                  </div>
                </div>
              </div>
            )}

            {tab === 'trash' && (
              <div className="space-y-4 text-xs">
                <div className="flex items-center justify-between">
                  <h2 className="text-sm font-semibold">Trash ({trashTotal})</h2>
                  {trashTotal > 0 && !confirmEmptyTrash && (
                    <button
                      type="button"
                      onClick={() => setConfirmEmptyTrash(true)}
                      className="rounded-xl bg-red-500/12 px-3 py-1.5 font-medium text-red-600 dark:text-red-400 cursor-pointer"
                    >
                      Empty Trash
                    </button>
                  )}
                </div>

                {confirmEmptyTrash && (
                  <div className="flex items-center justify-between rounded-xl border border-red-500/35 bg-red-500/10 p-3">
                    <span>Permanently delete all {trashTotal} items? This cannot be undone.</span>
                    <div className="flex gap-2">
                      <button
                        type="button"
                        autoFocus
                        onClick={() => setConfirmEmptyTrash(false)}
                        className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-1 cursor-pointer"
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          try {
                            await api.emptyTrash();
                            setConfirmEmptyTrash(false);
                            await refreshWorkspace();
                            pushToast({ kind: 'success', message: 'Trash emptied' });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className="rounded-lg bg-red-600 px-2.5 py-1 font-medium text-white cursor-pointer"
                      >
                        Delete Forever
                      </button>
                    </div>
                  </div>
                )}

                {confirmPermanentItem && (
                  <div className="flex items-center justify-between rounded-xl border border-red-500/35 bg-red-500/10 p-3">
                    <span>Permanently delete &ldquo;{confirmPermanentItem.label}&rdquo;? This cannot be undone.</span>
                    <div className="flex gap-2">
                      <button
                        type="button"
                        autoFocus
                        onClick={() => setConfirmPermanentItem(null)}
                        className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2.5 py-1 cursor-pointer"
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          try {
                            if (confirmPermanentItem.kind === 'note') await api.deleteNote(confirmPermanentItem.id, true);
                            else if (confirmPermanentItem.kind === 'folder') await api.deleteFolder(confirmPermanentItem.id, true);
                            else if (confirmPermanentItem.kind === 'collection') await api.deleteCollection(confirmPermanentItem.id, true);
                            else await api.deleteWhiteboard(confirmPermanentItem.id, true);
                            setConfirmPermanentItem(null);
                            await refreshWorkspace();
                            pushToast({ kind: 'success', message: 'Deleted permanently' });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className="rounded-lg bg-red-600 px-2.5 py-1 font-medium text-white cursor-pointer"
                      >
                        Delete Permanently
                      </button>
                    </div>
                  </div>
                )}

                {trashTotal === 0 ? (
                  <div className="py-10 text-center text-[var(--mote-muted)]">Trash is empty.</div>
                ) : (
                  <div className="divide-y divide-[var(--mote-border)] rounded-xl border border-[var(--mote-border)]">
                    {trashedNotes.map((n) => (
                      <div key={n.id} className="flex items-center justify-between gap-2 px-3.5 py-2.5">
                        <div className="min-w-0">
                          <div className="truncate font-medium">{n.title || 'Untitled'}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Note · deleted {formatRelativeTime(n.deleted_at)}</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                await api.restoreNote(n.id);
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: `Restored "${n.title || 'Untitled'}"` });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                          >
                            <RotateCcw className="h-3 w-3" /> Restore
                          </button>
                          <button
                            type="button"
                            title="Delete permanently"
                            onClick={() => setConfirmPermanentItem({ kind: 'note', id: n.id, label: n.title || 'Untitled' })}
                            className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    ))}
                    {trashedFolders.map((f) => (
                      <div key={f.id} className="flex items-center justify-between gap-2 px-3.5 py-2.5">
                        <div className="min-w-0">
                          <div className="truncate font-medium">{f.name}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Folder</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                await api.restoreFolder(f.id);
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: `Restored "${f.name}"` });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                          >
                            <RotateCcw className="h-3 w-3" /> Restore
                          </button>
                          <button
                            type="button"
                            title="Delete permanently"
                            onClick={() => setConfirmPermanentItem({ kind: 'folder', id: f.id, label: f.name })}
                            className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    ))}
                    {trashedCollections.map((c) => (
                      <div key={c.id} className="flex items-center justify-between gap-2 px-3.5 py-2.5">
                        <div className="min-w-0">
                          <div className="truncate font-medium">{c.name}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Collection</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                await api.restoreCollection(c.id);
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: `Restored "${c.name}"` });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                          >
                            <RotateCcw className="h-3 w-3" /> Restore
                          </button>
                          <button
                            type="button"
                            title="Delete permanently"
                            onClick={() => setConfirmPermanentItem({ kind: 'collection', id: c.id, label: c.name })}
                            className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    ))}
                    {trashedBoards.map((w) => (
                      <div key={w.id} className="flex items-center justify-between gap-2 px-3.5 py-2.5">
                        <div className="min-w-0">
                          <div className="truncate font-medium">{w.title}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Canvas</div>
                        </div>
                        <div className="flex shrink-0 items-center gap-1.5">
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                await api.restoreWhiteboard(w.id);
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: `Restored "${w.title}"` });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                          >
                            <RotateCcw className="h-3 w-3" /> Restore
                          </button>
                          <button
                            type="button"
                            title="Delete permanently"
                            onClick={() => setConfirmPermanentItem({ kind: 'whiteboard', id: w.id, label: w.title })}
                            className="rounded-lg p-1 text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {tab === 'data' && (
              <div className="space-y-5 text-xs">
                <div>
                  <h2 className="text-sm font-semibold">Workspace Archive (.zip)</h2>
                  <p className="mt-0.5 text-[var(--mote-muted)]">
                    Full lossless backup of all notes, collections, canvases, folders, and attachments.
                  </p>
                  <div className="mt-3 flex flex-wrap gap-2.5">
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          const bytes = await api.exportZipBlob(false);
                          const saved = await window.moteDesktop?.saveFile({
                            title: 'Export Workspace Backup',
                            defaultPath: 'mote-backup.zip',
                            content: bytes,
                            filters: [{ name: 'ZIP Archive', extensions: ['zip'] }],
                          });
                          if (saved) pushToast({ kind: 'success', message: 'Backup exported' });
                        } catch (err) {
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        }
                      }}
                      className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--mote-accent)] px-3.5 py-2 font-medium text-white cursor-pointer"
                    >
                      <Download className="h-3.5 w-3.5" />
                      Export Workspace (.zip)
                    </button>

                    <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--mote-border)] px-3.5 py-2 font-medium hover:border-[var(--mote-accent)]">
                      <Upload className="h-3.5 w-3.5" />
                      Import Backup (.zip)
                      <input
                        type="file"
                        accept=".zip"
                        className="hidden"
                        onChange={async (e) => {
                          const f = e.target.files?.[0];
                          e.target.value = '';
                          if (!f) return;
                          try {
                            await api.importZip(f);
                            await refreshWorkspace();
                            pushToast({ kind: 'success', message: 'Backup imported' });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                      />
                    </label>
                  </div>
                </div>

                <div className="border-t border-[var(--mote-border)] pt-4">
                  <h2 className="text-sm font-semibold">Import Markdown</h2>
                  <p className="mt-0.5 text-[var(--mote-muted)]">
                    Copy-only import from Obsidian, Logseq, or plain Markdown folders. WikiLinks and nested subfolders are preserved without altering originals.
                  </p>
                  <div className="mt-3 flex flex-wrap gap-2.5">
                    <label
                      className={`inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--mote-border)] px-3.5 py-2 font-medium hover:border-[var(--mote-accent)] ${
                        importingMd ? 'pointer-events-none opacity-60' : ''
                      }`}
                    >
                      <FileText className="h-3.5 w-3.5" />
                      {importingMd ? 'Importing…' : 'Import Markdown Files…'}
                      <input
                        type="file"
                        multiple
                        accept=".md,.markdown,.txt"
                        className="hidden"
                        onChange={(e) => {
                          const files = e.target.files;
                          void importMarkdownFileList(files).finally(() => {
                            e.target.value = '';
                          });
                        }}
                      />
                    </label>

                    <label
                      className={`inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--mote-border)] px-3.5 py-2 font-medium hover:border-[var(--mote-accent)] ${
                        importingMd ? 'pointer-events-none opacity-60' : ''
                      }`}
                    >
                      <FolderUp className="h-3.5 w-3.5" />
                      Import Markdown Folder…
                      <input
                        type="file"
                        multiple
                        webkitdirectory=""
                        className="hidden"
                        onChange={(e) => {
                          const files = e.target.files;
                          void importMarkdownFileList(files).finally(() => {
                            e.target.value = '';
                          });
                        }}
                      />
                    </label>
                  </div>
                </div>

                <div className="border-t border-[var(--mote-border)] pt-4">
                  <h2 className="text-sm font-semibold">Sample Content</h2>
                  <div className="mt-2.5">
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          await api.seedDemo(false);
                          await refreshWorkspace();
                          pushToast({ kind: 'success', message: 'Demo workspace loaded' });
                        } catch (err) {
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        }
                      }}
                      className="rounded-xl border border-[var(--mote-border)] px-3.5 py-2 hover:border-[var(--mote-accent)] cursor-pointer"
                    >
                      Load Demo Notes
                    </button>
                  </div>
                </div>
              </div>
            )}

            {tab === 'about' && (
              <div className="space-y-5 text-xs">
                <div className="flex items-start justify-between gap-3">
                  <div>
                    <h2 className="text-base font-bold">Mote {version}</h2>
                    <p className="mt-0.5 text-[var(--mote-muted)]">
                      Local-first workspace for notes, collections, and infinite canvases.
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={() => window.dispatchEvent(new CustomEvent('mote:replay-onboarding'))}
                    className="shrink-0 rounded-xl border border-[var(--mote-border)] px-3 py-1.5 font-medium hover:border-[var(--mote-accent)] cursor-pointer"
                  >
                    Replay welcome setup
                  </button>
                </div>

                {/* Software Updates */}
                <div className="space-y-3 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <div className="text-sm font-semibold">Software Updates</div>
                      <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">
                        {updateStatus?.last_checked_at
                          ? `Last checked ${formatRelativeTime(updateStatus.last_checked_at)}`
                          : 'Check GitHub Releases for new versions'}
                      </div>
                    </div>
                    <div className="flex items-center gap-2">
                      {updateStatus?.state === 'up_to_date' && (
                        <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-medium text-emerald-600 dark:text-emerald-400">
                          <CheckCircle2 className="h-3 w-3" /> Up to date
                        </span>
                      )}
                      {updateStatus?.state === 'available' && updateStatus.latest_version && (
                        <span className="rounded-full bg-[var(--mote-accent-soft)] px-2.5 py-0.5 font-medium text-[var(--mote-accent)]">
                          Update available: {updateStatus.latest_version}
                        </span>
                      )}
                      {updateStatus?.state === 'ready' && (
                        <span className="rounded-full bg-emerald-500/15 px-2.5 py-0.5 font-medium text-emerald-600 dark:text-emerald-400">
                          Ready to install
                        </span>
                      )}
                      <button
                        type="button"
                        disabled={updateStatus?.state === 'checking' || updateStatus?.state === 'downloading'}
                        onClick={async () => {
                          setUpdateStatus((prev) =>
                            prev
                              ? { ...prev, state: 'checking', error: undefined }
                              : { state: 'checking', current_version: version, update_available: false },
                          );
                          try {
                            const st = await api.checkForUpdates();
                            setUpdateStatus(st);
                            if (st.state === 'error' && st.error) {
                              pushToast({ kind: 'error', message: st.error });
                            } else if (st.update_available) {
                              pushToast({ kind: 'info', message: `Mote ${st.latest_version || ''} is available` });
                            } else {
                              pushToast({ kind: 'success', message: 'Mote is up to date' });
                            }
                          } catch (err) {
                            const msg = err instanceof Error ? err.message : String(err);
                            setUpdateStatus({
                              state: 'error',
                              current_version: version,
                              update_available: false,
                              error: msg,
                            });
                            pushToast({ kind: 'error', message: msg });
                          }
                        }}
                        className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-3 py-1.5 font-medium hover:border-[var(--mote-accent)] disabled:opacity-50 cursor-pointer"
                      >
                        <RefreshCw
                          className={`h-3.5 w-3.5 ${updateStatus?.state === 'checking' ? 'animate-spin' : ''}`}
                        />
                        {updateStatus?.state === 'checking' ? 'Checking…' : 'Check for Updates'}
                      </button>
                    </div>
                  </div>

                  {updateStatus?.state === 'error' && updateStatus.error && (
                    <div className="rounded-lg border border-red-500/35 bg-red-500/10 px-3 py-2 text-red-600 dark:text-red-400">
                      {updateStatus.error}
                    </div>
                  )}

                  {updateStatus?.state === 'downloading' && (
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--mote-muted)]">
                        <span>Downloading {updateStatus.asset_name || updateStatus.latest_version || 'update'}…</span>
                        <span className="font-mono">{Math.round(updateStatus.percent || 0)}%</span>
                      </div>
                      <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-500/20">
                        <div
                          className="h-full rounded-full bg-[var(--mote-accent)] transition-all"
                          style={{ width: `${Math.min(100, Math.max(4, updateStatus.percent || 0))}%` }}
                        />
                      </div>
                    </div>
                  )}

                  {(updateStatus?.state === 'available' || updateStatus?.state === 'ready') && (
                    <div className="space-y-2.5">
                      <div className="flex flex-wrap items-center gap-2">
                        {updateStatus.state === 'available' && (
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                const st = await api.downloadUpdate();
                                setUpdateStatus(st);
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--mote-accent)] px-3 py-1.5 font-medium text-white cursor-pointer"
                          >
                            <ArrowDownToLine className="h-3.5 w-3.5" />
                            Download &amp; Install
                          </button>
                        )}
                        {updateStatus.state === 'ready' && (
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                const st = await api.applyUpdate();
                                setUpdateStatus(st);
                                pushToast({
                                  kind: 'success',
                                  message: st.relaunch_needed
                                    ? 'Update applied — please restart Mote to finish'
                                    : 'Installer launched',
                                });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-600 px-3 py-1.5 font-medium text-white cursor-pointer"
                          >
                            Restart to Apply
                          </button>
                        )}
                        {updateStatus.release_url && (
                          <button
                            type="button"
                            onClick={() => void window.moteDesktop?.openExternalUrl(updateStatus.release_url!)}
                            className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            <ExternalLink className="h-3 w-3" /> Release page
                          </button>
                        )}
                        {updateStatus.release_notes && (
                          <button
                            type="button"
                            onClick={() => setShowReleaseNotes((v) => !v)}
                            className="inline-flex items-center gap-1 rounded-lg border border-[var(--mote-border)] px-2.5 py-1.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            {showReleaseNotes ? (
                              <ChevronDown className="h-3 w-3" />
                            ) : (
                              <ChevronRight className="h-3 w-3" />
                            )}
                            Release notes
                          </button>
                        )}
                      </div>
                      {showReleaseNotes && updateStatus.release_notes && (
                        <pre className="max-h-48 overflow-y-auto whitespace-pre-wrap rounded-lg border border-[var(--mote-border)] bg-[var(--mote-card)] p-3 font-sans text-[11px] leading-relaxed text-[var(--mote-fg)]">
                          {updateStatus.release_notes}
                        </pre>
                      )}
                    </div>
                  )}

                  <label className="flex items-center justify-between border-t border-[var(--mote-border)] pt-3 cursor-pointer">
                    <div>
                      <div className="font-medium">Auto-check for updates</div>
                      <div className="text-[11px] text-[var(--mote-muted)]">
                        Check quietly on launch without interrupting your work
                      </div>
                    </div>
                    <input
                      type="checkbox"
                      checked={Boolean(desktopSettings.auto_check_updates)}
                      onChange={(e) => void updateDesktopSettings({ auto_check_updates: e.target.checked })}
                      className="h-4 w-4 accent-[var(--mote-accent)]"
                    />
                  </label>
                </div>

                <div className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3.5">
                  <div className="font-medium">Active Vault</div>
                  <div className="mt-1 truncate font-mono text-[11px] text-[var(--mote-muted)]">{dataDir || '~/.mote'}</div>
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
