import React, { useEffect, useState } from 'react';
import {
  Activity,
  ChevronLeft,
  Cloud,
  Database,
  Download,
  FolderOpen,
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
import type { SidecarMetrics, SyncStatus } from '../types/mote';
import { formatRelativeTime } from '../utils/format';

type Tab = 'appearance' | 'workspace' | 'sync' | 'shortcuts' | 'trash' | 'data' | 'about';

export default function SettingsView({ initialTab = 'appearance' }: { initialTab?: Tab }) {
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
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [recordingHotkey, setRecordingHotkey] = useState(false);
  const [sidecarMetrics, setSidecarMetrics] = useState<SidecarMetrics | null>(null);
  const [electronMem, setElectronMem] = useState<{ totalWorkingSetMB: number; metrics: Array<{ pid: number; type: string; workingSetMB: number }> } | null>(null);

  useEffect(() => {
    void api.getSyncStatus().then((st) => {
      setSyncStatus(st);
      setSyncDirDraft(st.sync_dir || '');
    }).catch(() => {});
  }, [api]);

  useEffect(() => {
    if (tab !== 'about') return;
    const poll = () => {
      void api.getSidecarMetrics().then(setSidecarMetrics).catch(() => {});
      void window.moteDesktop?.getPerfSnapshot().then((s) => setElectronMem({ totalWorkingSetMB: s.totalWorkingSetMB, metrics: s.metrics })).catch(() => {});
    };
    poll();
    const id = setInterval(poll, 3000);
    return () => clearInterval(id);
  }, [api, tab]);

  // Global hotkey recorder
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
      const key = e.key === ' ' ? 'Space' : e.key.length === 1 ? e.key.toUpperCase() : e.key;
      parts.push(key);
      const combo = parts.join('+');
      setRecordingHotkey(false);
      void updateDesktopSettings({ quicknote_hotkey: combo });
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [recordingHotkey, updateDesktopSettings]);

  const trashedNotes = (workspace?.notes || []).filter((n) => n.deleted_at);
  const trashedFolders = (workspace?.folders || []).filter((f) => f.deleted_at);
  const trashedCollections = (workspace?.databases || []).filter((d) => d.deleted_at);
  const trashedBoards = (workspace?.whiteboards || []).filter((w) => w.deleted_at);
  const trashTotal = trashedNotes.length + trashedFolders.length + trashedCollections.length + trashedBoards.length;

  const navItems: Array<[Tab, string, React.ComponentType<{ className?: string }>]> = [
    ['appearance', 'Appearance', Palette],
    ['workspace', 'Vaults', FolderOpen],
    ['sync', 'Encrypted Sync', Cloud],
    ['shortcuts', 'Shortcuts', Keyboard],
    ['trash', `Trash (${trashTotal})`, Trash2],
    ['data', 'Backup & Import', Database],
    ['about', 'Performance & About', Activity],
  ];

  return (
    <div data-mote-scroll="primary" className="h-full overflow-y-auto px-6 pb-20 pt-5 md:px-10">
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

        <div className="grid grid-cols-1 gap-6 md:grid-cols-[200px_1fr]">
          {/* Left Tab Nav */}
          <nav className="space-y-1">
            {navItems.map(([id, label, Icon]) => (
              <button
                key={id}
                type="button"
                onClick={() => setTab(id)}
                className={`flex w-full items-center gap-2.5 rounded-xl px-3 py-2 text-left text-xs font-medium cursor-pointer ${
                  tab === id
                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'text-[var(--mote-muted)] hover:bg-zinc-500/8 hover:text-[var(--mote-fg)]'
                }`}
              >
                <Icon className="h-4 w-4" />
                <span>{label}</span>
              </button>
            ))}
          </nav>

          {/* Right Pane */}
          <div className="mote-card rounded-2xl p-6 space-y-6">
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
                  </div>
                  <input
                    type="password"
                    value={passphraseDraft}
                    onChange={(e) => setPassphraseDraft(e.target.value)}
                    placeholder="Encryption passphrase"
                    className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 outline-none"
                  />
                  <div className="flex flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          const st = await api.putSyncConfig({
                            enabled: true,
                            sync_dir: syncDirDraft,
                            passphrase: passphraseDraft || undefined,
                          });
                          setSyncStatus(st);
                          setPassphraseDraft('');
                          pushToast({ kind: 'success', message: 'Encrypted sync enabled' });
                        } catch (err) {
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        }
                      }}
                      className="rounded-xl bg-[var(--mote-accent)] px-3.5 py-2 font-medium text-white cursor-pointer"
                    >
                      Enable / Update Sync
                    </button>
                    {syncStatus?.enabled && (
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
                        {syncStatus.locked ? (
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                const st = await api.syncUnlock(passphraseDraft);
                                setSyncStatus(st);
                                setPassphraseDraft('');
                                pushToast({ kind: 'success', message: 'Sync unlocked' });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className="rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                          >
                            Unlock
                          </button>
                        ) : (
                          <button
                            type="button"
                            onClick={async () => {
                              const st = await api.syncLock();
                              setSyncStatus(st);
                              pushToast({ kind: 'info', message: 'Sync locked' });
                            }}
                            className="rounded-xl border border-[var(--mote-border)] px-3 py-2 cursor-pointer"
                          >
                            Lock
                          </button>
                        )}
                      </>
                    )}
                  </div>
                </div>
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
                        onClick={() => setConfirmEmptyTrash(false)}
                        className="rounded-lg border border-[var(--mote-border)] px-2.5 py-1 cursor-pointer"
                      >
                        Cancel
                      </button>
                      <button
                        type="button"
                        onClick={async () => {
                          await api.emptyTrash();
                          setConfirmEmptyTrash(false);
                          await refreshWorkspace();
                          pushToast({ kind: 'success', message: 'Trash emptied' });
                        }}
                        className="rounded-lg bg-red-600 px-2.5 py-1 font-medium text-white cursor-pointer"
                      >
                        Delete Forever
                      </button>
                    </div>
                  </div>
                )}

                {trashTotal === 0 ? (
                  <div className="py-10 text-center text-[var(--mote-muted)]">Trash is empty.</div>
                ) : (
                  <div className="divide-y divide-[var(--mote-border)] rounded-xl border border-[var(--mote-border)]">
                    {trashedNotes.map((n) => (
                      <div key={n.id} className="flex items-center justify-between px-3.5 py-2.5">
                        <div>
                          <div className="font-medium">{n.title || 'Untitled'}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Note · deleted {formatRelativeTime(n.deleted_at)}</div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await api.restoreNote(n.id);
                            await refreshWorkspace();
                            pushToast({ kind: 'success', message: `Restored "${n.title || 'Untitled'}"` });
                          }}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                        >
                          <RotateCcw className="h-3 w-3" /> Restore
                        </button>
                      </div>
                    ))}
                    {trashedFolders.map((f) => (
                      <div key={f.id} className="flex items-center justify-between px-3.5 py-2.5">
                        <div>
                          <div className="font-medium">{f.name}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Folder</div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await api.restoreFolder(f.id);
                            await refreshWorkspace();
                          }}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                        >
                          <RotateCcw className="h-3 w-3" /> Restore
                        </button>
                      </div>
                    ))}
                    {trashedCollections.map((c) => (
                      <div key={c.id} className="flex items-center justify-between px-3.5 py-2.5">
                        <div>
                          <div className="font-medium">{c.name}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Collection</div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await api.restoreCollection(c.id);
                            await refreshWorkspace();
                          }}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                        >
                          <RotateCcw className="h-3 w-3" /> Restore
                        </button>
                      </div>
                    ))}
                    {trashedBoards.map((w) => (
                      <div key={w.id} className="flex items-center justify-between px-3.5 py-2.5">
                        <div>
                          <div className="font-medium">{w.title}</div>
                          <div className="text-[11px] text-[var(--mote-muted)]">Canvas</div>
                        </div>
                        <button
                          type="button"
                          onClick={async () => {
                            await api.restoreWhiteboard(w.id);
                            await refreshWorkspace();
                          }}
                          className="inline-flex items-center gap-1 rounded-lg bg-[var(--mote-accent-soft)] px-2.5 py-1 text-[var(--mote-accent)] cursor-pointer"
                        >
                          <RotateCcw className="h-3 w-3" /> Restore
                        </button>
                      </div>
                    ))}
                  </div>
                )}
              </div>
            )}

            {tab === 'data' && (
              <div className="space-y-4 text-xs">
                <h2 className="text-sm font-semibold">Backup & Import</h2>
                <div className="flex flex-wrap gap-2.5">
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

                  <button
                    type="button"
                    onClick={async () => {
                      await api.seedDemo(false);
                      await refreshWorkspace();
                      pushToast({ kind: 'success', message: 'Demo workspace loaded' });
                    }}
                    className="rounded-xl border border-[var(--mote-border)] px-3.5 py-2 cursor-pointer"
                  >
                    Load Demo Notes
                  </button>
                </div>
              </div>
            )}

            {tab === 'about' && (
              <div className="space-y-4 text-xs">
                <div>
                  <h2 className="text-base font-bold">Mote {version}</h2>
                  <p className="mt-0.5 text-[var(--mote-muted)]">Electron + Pure-Go Sidecar · Local-first SQLite WAL + FTS5 + E2EE Sync</p>
                </div>

                <div className="grid grid-cols-2 gap-3">
                  <div className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3">
                    <div className="text-[11px] text-[var(--mote-muted)]">Go Sidecar Heap / Sys</div>
                    <div className="mt-1 font-mono text-base font-semibold">
                      {sidecarMetrics
                        ? `${sidecarMetrics.heap_alloc_mb.toFixed(1)} / ${sidecarMetrics.sys_mb.toFixed(1)} MiB`
                        : '—'}
                    </div>
                    {sidecarMetrics && (
                      <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">
                        PID {sidecarMetrics.pid} · {sidecarMetrics.num_goroutines} goroutines
                      </div>
                    )}
                  </div>

                  <div className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3">
                    <div className="text-[11px] text-[var(--mote-muted)]">Electron Total Working Set</div>
                    <div className="mt-1 font-mono text-base font-semibold">
                      {electronMem ? `${electronMem.totalWorkingSetMB.toFixed(1)} MiB` : 'Browser Mode'}
                    </div>
                    {electronMem && (
                      <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">
                        {electronMem.metrics.length} processes
                      </div>
                    )}
                  </div>
                </div>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
