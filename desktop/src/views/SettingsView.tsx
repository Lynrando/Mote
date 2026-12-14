import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowDownToLine,
  ArrowLeft,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Cloud,
  Download,
  ExternalLink,
  FileText,
  Folder,
  FolderOpen,
  FolderUp,
  KeyRound,
  Layers,
  Lock,
  LockOpen,
  RefreshCw,
  RotateCcw,
  Shapes,
  Trash2,
  Upload,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft } from '../components/TopbarSlot';
import type { SyncStatus, UpdateStatus } from '../types/mote';
import { formatRelativeTime, modKey } from '../utils/format';

type LegacyTab = 'appearance' | 'workspace' | 'sync' | 'shortcuts' | 'trash' | 'data' | 'about' | 'sync-data';
type SettingsTab = 'appearance' | 'sync-data' | 'shortcuts' | 'trash';

function normalizeTab(t?: LegacyTab): SettingsTab {
  if (t === 'shortcuts') return 'shortcuts';
  if (t === 'trash') return 'trash';
  if (t === 'workspace' || t === 'sync' || t === 'data' || t === 'about' || t === 'sync-data') return 'sync-data';
  return 'appearance';
}

function PillSwitch({
  checked,
  onChange,
  ariaLabel,
}: {
  checked: boolean;
  onChange: (next: boolean) => void;
  ariaLabel?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-[18.4px] w-[32px] shrink-0 items-center rounded-full transition-colors duration-150 cursor-pointer ${
        checked ? 'bg-[var(--mote-accent)]' : 'bg-zinc-500/28 dark:bg-white/18'
      }`}
    >
      <span
        className={`inline-block h-[14.4px] w-[14.4px] rounded-full bg-white shadow-[0_1px_2.5px_rgba(0,0,0,0.28)] transition-transform duration-150 ${
          checked ? 'translate-x-[15.6px]' : 'translate-x-[2px]'
        }`}
      />
    </button>
  );
}

function MiniWindowThemePreview({ mode }: { mode: 'system' | 'light' | 'dark' }) {
  const renderDesktopMock = (dark: boolean) => (
    <div
      className={`absolute inset-0 flex gap-[5px] p-[7px] ${
        dark
          ? 'bg-gradient-to-br from-[#0e1526] via-[#121928] to-[#1a1628]'
          : 'bg-gradient-to-br from-[#eef4fc] via-[#f4f7fc] to-[#f7eff9]'
      }`}
    >
      {/* Mini floating sidebar island */}
      <div
        className={`flex w-[32%] flex-col gap-[4px] rounded-[7px] p-[5px] ${
          dark
            ? 'bg-white/[0.08] ring-1 ring-inset ring-white/[0.10]'
            : 'bg-white/75 ring-1 ring-inset ring-black/[0.06]'
        }`}
      >
        <div className="flex items-center gap-[2.5px] pb-[2px]">
          <span className="h-[4px] w-[4px] rounded-full bg-[#ff5f57]" />
          <span className="h-[4px] w-[4px] rounded-full bg-[#febc2e]" />
          <span className="h-[4px] w-[4px] rounded-full bg-[#28c840]" />
        </div>
        <div className={`h-[4px] w-full rounded-full ${dark ? 'bg-white/22' : 'bg-black/14'}`} />
        <div className={`h-[3.5px] w-4/5 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
        <div className={`h-[3.5px] w-3/4 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
        <div className={`mt-auto h-[3.5px] w-2/3 rounded-full ${dark ? 'bg-white/10' : 'bg-black/7'}`} />
      </div>

      {/* Mini document canvas */}
      <div className="flex flex-1 flex-col gap-[5px] pt-[2px]">
        <div className="flex items-center justify-between">
          <div className={`h-[7px] w-[42%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
          <div className={`h-[7px] w-[22%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
        </div>
        <div
          className={`flex flex-1 flex-col gap-[4.5px] rounded-[7px] p-[7px] ${
            dark
              ? 'bg-white/[0.06] ring-1 ring-inset ring-white/[0.08]'
              : 'bg-white/88 ring-1 ring-inset ring-black/[0.05]'
          }`}
        >
          <div className={`h-[5px] w-[58%] rounded-full ${dark ? 'bg-white/45' : 'bg-black/32'}`} />
          <div className={`h-[3.5px] w-[92%] rounded-full ${dark ? 'bg-white/18' : 'bg-black/12'}`} />
          <div className={`h-[3.5px] w-[84%] rounded-full ${dark ? 'bg-white/18' : 'bg-black/12'}`} />
          <div className={`h-[3.5px] w-[66%] rounded-full ${dark ? 'bg-white/14' : 'bg-black/9'}`} />
        </div>
      </div>
    </div>
  );

  return (
    <div className="relative h-[104px] w-full overflow-hidden rounded-[12px] border border-black/10 dark:border-white/12 shadow-[inset_0_0.5px_0_rgba(255,255,255,0.45)]">
      {mode === 'system' ? (
        <>
          {renderDesktopMock(false)}
          <div
            className="absolute inset-0"
            style={{ clipPath: 'polygon(100% 0, 100% 100%, 0 100%)' }}
          >
            {renderDesktopMock(true)}
          </div>
          <div
            aria-hidden
            className="pointer-events-none absolute inset-0"
            style={{
              background:
                'linear-gradient(to bottom right, transparent calc(50% - 0.5px), rgba(148,163,184,0.45) 50%, transparent calc(50% + 0.5px))',
            }}
          />
        </>
      ) : (
        renderDesktopMock(mode === 'dark')
      )}
    </div>
  );
}

function MiniWindowWidthPreview({ width }: { width: 'standard' | 'wide' | 'full' }) {
  const colPct = width === 'standard' ? 'w-[54%]' : width === 'wide' ? 'w-[76%]' : 'w-[94%]';
  return (
    <div className="relative flex h-[104px] w-full flex-col overflow-hidden rounded-[12px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-[8px]">
      <div className="flex items-center gap-[3px] pb-[6px]">
        <span className="h-[4.5px] w-[4.5px] rounded-full bg-[#ff5f57]/85" />
        <span className="h-[4.5px] w-[4.5px] rounded-full bg-[#febc2e]/85" />
        <span className="h-[4.5px] w-[4.5px] rounded-full bg-[#28c840]/85" />
      </div>
      <div className="flex flex-1 flex-col items-center justify-center">
        <div className={`flex flex-col gap-[5px] transition-all ${colPct}`}>
          <div className="h-[6px] w-[48%] rounded-full bg-[var(--mote-fg)]/35" />
          <div className="h-[3.5px] w-full rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3.5px] w-[94%] rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3.5px] w-[88%] rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3.5px] w-[72%] rounded-full bg-[var(--mote-fg)]/12" />
        </div>
      </div>
    </div>
  );
}

export default function SettingsView({
  initialTab = 'appearance',
  useGlobalTopbar = false,
}: {
  initialTab?: LegacyTab;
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

  const [tab, setTab] = useState<SettingsTab>(() => normalizeTab(initialTab));
  useEffect(() => {
    setTab(normalizeTab(initialTab));
  }, [initialTab]);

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
    if (tab !== 'sync-data') return;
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

  const tabs: Array<{ id: SettingsTab; label: string; count?: number }> = [
    { id: 'appearance', label: 'Appearance' },
    { id: 'sync-data', label: 'Sync & Data' },
    { id: 'shortcuts', label: 'Shortcuts' },
    { id: 'trash', label: 'Trash', count: trashTotal },
  ];

  const shortcutGroups = useMemo(
    () => [
      {
        title: 'General',
        rows: [
          ['Command Palette & Search', modKey('CmdOrCtrl+K')],
          ['New Note', modKey('CmdOrCtrl+N')],
          ['Toggle Sidebar', modKey('CmdOrCtrl+\\')],
          ['Toggle Split View', modKey('CmdOrCtrl+Alt+\\')],
          ['Hidden Space', modKey('CmdOrCtrl+Shift+H')],
          ['Open Settings', modKey('CmdOrCtrl+,')],
          ['Keyboard Shortcuts', modKey('CmdOrCtrl+/')],
        ],
      },
      {
        title: 'Navigation & Editor',
        rows: [
          ['Navigate Back / Forward', `${modKey('CmdOrCtrl+[')} / ${modKey('CmdOrCtrl+]')}`],
          ['Find in Note', modKey('CmdOrCtrl+F')],
          ['Find & Replace', modKey('CmdOrCtrl+H')],
          ['Focus Mode', modKey('CmdOrCtrl+Shift+F')],
          ['Insert Slash Command', '/'],
          ['Insert WikiLink', '[['],
        ],
      },
    ],
    [],
  );

  return (
    <div
      data-mote-scroll="primary"
      className={`h-full overflow-y-auto px-6 pb-20 md:px-10 ${useGlobalTopbar ? 'pt-[80px]' : 'pt-6'}`}
    >
      {/* 1:1 main Settings Topbar: single left pill `← Back | Settings`, zero right pill */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-2 rounded-full pr-3.5 pl-2.5 text-[13px]">
          <button
            type="button"
            onClick={() => navigate({ kind: 'home' })}
            className="inline-flex items-center gap-1 rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ArrowLeft className="h-[13.5px] w-[13.5px]" />
            <span>Back</span>
          </button>
          <span className="h-[14px] w-[0.5px] bg-[var(--mote-border-strong)]" />
          <span className="font-semibold text-[var(--mote-fg)]">Settings</span>
        </div>
      </TopbarLeft>

      <div className="mx-auto max-w-[780px]">
        {/* Header Row: Title Left + 4-Tab Tahoe Liquid Glass Segmented Pill Bar Right */}
        <div className="mb-6 flex flex-wrap items-center justify-between gap-3">
          <h1 className="text-[24px] font-bold tracking-[-0.02em] text-[var(--mote-fg)]">Settings</h1>

          <nav
            aria-label="Settings sections"
            className="mote-glass-pill inline-flex h-[36px] items-center gap-[1px] rounded-full p-[2.5px]"
          >
            {tabs.map((t) => {
              const active = tab === t.id;
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => setTab(t.id)}
                  className={`inline-flex h-[31px] items-center gap-1.5 rounded-full px-3.5 text-[12.5px] whitespace-nowrap transition-colors cursor-pointer ${
                    active
                      ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                      : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                  }`}
                >
                  <span>{t.label}</span>
                  {typeof t.count === 'number' && t.count > 0 && (
                    <span className="rounded-full bg-zinc-500/15 px-1.5 py-[0.5px] text-[10.5px] tabular-nums">
                      {t.count}
                    </span>
                  )}
                </button>
              );
            })}
          </nav>
        </div>

        {/* Tab 1: Appearance */}
        {tab === 'appearance' && (
          <div className="space-y-4">
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
              {/* Theme — 104px miniature macOS window previews */}
              <div className="p-5">
                <div className="mb-3">
                  <h2 className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Theme</h2>
                  <p className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                    Match macOS automatically or pick a dedicated Light or Dark glass canvas.
                  </p>
                </div>
                <div className="grid grid-cols-3 gap-3.5">
                  {(
                    [
                      ['system', 'System'],
                      ['light', 'Light'],
                      ['dark', 'Dark'],
                    ] as const
                  ).map(([mode, label]) => {
                    const selected = prefs.theme_mode === mode;
                    return (
                      <button
                        key={mode}
                        type="button"
                        onClick={() => void updatePrefs({ theme_mode: mode })}
                        className={`group flex flex-col gap-2 rounded-[16px] border p-2 text-left transition-all cursor-pointer ${
                          selected
                            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)]/[0.05] ring-2 ring-[var(--mote-accent)]/20'
                            : 'border-[var(--mote-border)] hover:border-[var(--mote-border-strong)]'
                        }`}
                      >
                        <MiniWindowThemePreview mode={mode} />
                        <div className="flex items-center justify-between px-1 pb-0.5">
                          <span className={`text-[12.5px] ${selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)] group-hover:text-[var(--mote-fg)]'}`}>
                            {label}
                          </span>
                          {selected && (
                            <span className="inline-flex h-4 w-4 items-center justify-center rounded-full bg-[var(--mote-accent)] text-white">
                              <Check className="h-2.5 w-2.5" strokeWidth={3} />
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Default Page Width — 104px miniature window previews */}
              <div className="p-5">
                <div className="mb-3">
                  <h2 className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Page width</h2>
                  <p className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                    Default column width for newly opened notes. Can be overridden per note.
                  </p>
                </div>
                <div className="grid grid-cols-3 gap-3.5">
                  {(
                    [
                      ['standard', 'Standard'],
                      ['wide', 'Wide'],
                      ['full', 'Full'],
                    ] as const
                  ).map(([w, label]) => {
                    const selected = prefs.page_width === w;
                    return (
                      <button
                        key={w}
                        type="button"
                        onClick={() => void updatePrefs({ page_width: w })}
                        className={`group flex flex-col gap-2 rounded-[16px] border p-2 text-left transition-all cursor-pointer ${
                          selected
                            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)]/[0.05] ring-2 ring-[var(--mote-accent)]/20'
                            : 'border-[var(--mote-border)] hover:border-[var(--mote-border-strong)]'
                        }`}
                      >
                        <MiniWindowWidthPreview width={w} />
                        <div className="flex items-center justify-between px-1 pb-0.5">
                          <span className={`text-[12.5px] ${selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)] group-hover:text-[var(--mote-fg)]'}`}>
                            {label}
                          </span>
                          {selected && (
                            <span className="inline-flex h-4 w-4 items-center justify-center rounded-full bg-[var(--mote-accent)] text-white">
                              <Check className="h-2.5 w-2.5" strokeWidth={3} />
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>

              {/* Inline Text Size Row — 32px full-pill segmented control */}
              <div className="flex flex-wrap items-center justify-between gap-4 px-5 py-4">
                <div>
                  <div className="text-[13px] font-semibold text-[var(--mote-fg)]">Text size</div>
                  <div className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                    Scale interface chrome and reading typography
                  </div>
                </div>
                <div className="mote-glass-pill inline-flex h-[32px] items-center rounded-full p-[2px]">
                  {(
                    [
                      ['small', 'Small'],
                      ['default', 'Default'],
                      ['large', 'Large'],
                    ] as const
                  ).map(([sz, label]) => (
                    <button
                      key={sz}
                      type="button"
                      onClick={() => void updatePrefs({ ui_font_scale: sz })}
                      className={`h-[28px] rounded-full px-3.5 text-[12px] transition-colors cursor-pointer ${
                        prefs.ui_font_scale === sz
                          ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]'
                          : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            </div>

            {/* Behavior & Window Toggles — edge-to-edge card row separators with pill switches */}
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Reduce transparency</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">Use opaque high-contrast surfaces</div>
                </div>
                <PillSwitch
                  ariaLabel="Reduce transparency"
                  checked={Boolean(prefs.opaque_window)}
                  onChange={(v) => void updatePrefs({ opaque_window: v })}
                />
              </div>

              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Keep running in background on close</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">Keep global Quick Note instant on macOS</div>
                </div>
                <PillSwitch
                  ariaLabel="Keep running in background on close"
                  checked={Boolean(desktopSettings.hide_on_close)}
                  onChange={(v) => void updateDesktopSettings({ hide_on_close: v })}
                />
              </div>

              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Show Hidden in sidebar</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">
                    Always accessible via shortcut even when hidden from sidebar
                  </div>
                </div>
                <PillSwitch
                  ariaLabel="Show Hidden in sidebar"
                  checked={Boolean(desktopSettings.show_hidden_in_sidebar)}
                  onChange={(v) => void updateDesktopSettings({ show_hidden_in_sidebar: v })}
                />
              </div>

              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Offline spellcheck</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">
                    Underline spelling errors and show suggestions on right-click
                  </div>
                </div>
                <PillSwitch
                  ariaLabel="Offline spellcheck"
                  checked={Boolean(desktopSettings.spellcheck)}
                  onChange={(v) => void updateDesktopSettings({ spellcheck: v })}
                />
              </div>

              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Backspace at start of note focuses title</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">
                    Move cursor to the title when pressing Backspace at the top of a note
                  </div>
                </div>
                <PillSwitch
                  ariaLabel="Backspace at start of note focuses title"
                  checked={prefs.backspace_to_title !== false}
                  onChange={(v) => void updatePrefs({ backspace_to_title: v })}
                />
              </div>
            </div>
          </div>
        )}

        {/* Tab 2: Sync & Data (Encrypted Sync + Vaults + Backup & Import + Software Updates) */}
        {tab === 'sync-data' && (
          <div className="space-y-4 text-[12.5px]">
            {/* Encrypted Cloud Folder Sync */}
            <div className="mote-card space-y-4 rounded-[22px] p-5">
              <div className="flex items-start justify-between gap-3">
                <div className="flex items-start gap-2.5">
                  <div className="mt-0.5 flex h-7 w-7 shrink-0 items-center justify-center rounded-[8px] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                    <Cloud className="h-4 w-4" />
                  </div>
                  <div>
                    <h2 className="text-[14px] font-semibold text-[var(--mote-fg)]">
                      End-to-End Encrypted Cloud Folder Sync
                    </h2>
                    <p className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                      XChaCha20-Poly1305 + Argon2id across iCloud, Google Drive, Dropbox, or Syncthing.
                    </p>
                  </div>
                </div>
                {syncStatus?.enabled && (
                  <span className="inline-flex shrink-0 items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-[11.5px] font-medium text-emerald-600 dark:text-emerald-400">
                    {syncStatus.locked ? <Lock className="h-3 w-3" /> : <LockOpen className="h-3 w-3" />}
                    {syncStatus.locked ? 'Locked' : 'Active'}
                  </span>
                )}
              </div>

              {pendingRecoveryKey && (
                <div className="space-y-2.5 rounded-[16px] border border-amber-500/40 bg-amber-500/10 p-3.5">
                  <div className="font-semibold text-amber-700 dark:text-amber-300">
                    Save Your Recovery Key Now (Shown Once)
                  </div>
                  <p className="text-[11.5px] text-[var(--mote-muted)]">
                    If you forget your sync passphrase, this recovery key is the only way to unlock your encrypted sync folder.
                  </p>
                  <div className="select-all rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 font-mono text-xs">
                    {pendingRecoveryKey}
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <button
                      type="button"
                      onClick={async () => {
                        await navigator.clipboard.writeText(pendingRecoveryKey);
                        pushToast({ kind: 'success', message: 'Recovery key copied' });
                      }}
                      className="mote-glass-pill rounded-full px-3 py-1 text-xs font-medium cursor-pointer"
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
                      className="mote-glass-pill rounded-full px-3 py-1 text-xs font-medium cursor-pointer"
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
                      className="mote-glass-accent rounded-full px-3.5 py-1 text-xs font-medium cursor-pointer"
                    >
                      I&apos;ve Saved It
                    </button>
                  </div>
                </div>
              )}

              {syncStatus?.last_error && (
                <div className="rounded-xl border border-red-500/35 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-400">
                  {syncStatus.last_error}
                </div>
              )}

              <div className="space-y-2.5">
                <div className="flex gap-2">
                  <input
                    value={syncDirDraft}
                    onChange={(e) => setSyncDirDraft(e.target.value)}
                    placeholder="Select a cloud-synced folder…"
                    className="flex-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 font-mono text-xs outline-none focus:border-[var(--mote-accent)]"
                  />
                  <button
                    type="button"
                    onClick={async () => {
                      const chosen = await window.moteDesktop?.pickFolder('Choose Sync Folder');
                      if (chosen) setSyncDirDraft(chosen);
                    }}
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                  >
                    Browse…
                  </button>
                  {syncDirDraft && window.moteDesktop && (
                    <button
                      type="button"
                      onClick={() => void window.moteDesktop?.showItemInFolder(syncDirDraft)}
                      className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                    >
                      Reveal
                    </button>
                  )}
                </div>

                {syncStatus?.enabled && syncStatus.locked ? (
                  <div className="space-y-2">
                    <div className="mote-glass-pill inline-flex rounded-full p-0.5 text-[11.5px]">
                      <button
                        type="button"
                        onClick={() => setUnlockKind('passphrase')}
                        className={`rounded-full px-3 py-1 cursor-pointer ${
                          unlockKind === 'passphrase' ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]' : 'text-[var(--mote-muted)]'
                        }`}
                      >
                        Passphrase
                      </button>
                      <button
                        type="button"
                        onClick={() => setUnlockKind('recovery_key')}
                        className={`rounded-full px-3 py-1 cursor-pointer ${
                          unlockKind === 'recovery_key' ? 'mote-glass-bubble font-medium text-[var(--mote-fg)]' : 'text-[var(--mote-muted)]'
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
                      className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 text-xs outline-none focus:border-[var(--mote-accent)]"
                    />
                  </div>
                ) : (
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    <input
                      type="password"
                      value={passphraseDraft}
                      onChange={(e) => setPassphraseDraft(e.target.value)}
                      placeholder="Encryption passphrase (min 8 chars)"
                      className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 text-xs outline-none focus:border-[var(--mote-accent)]"
                    />
                    <input
                      type="password"
                      value={confirmPassphraseDraft}
                      onChange={(e) => setConfirmPassphraseDraft(e.target.value)}
                      placeholder="Confirm passphrase"
                      className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 text-xs outline-none focus:border-[var(--mote-accent)]"
                    />
                  </div>
                )}

                <div className="flex flex-wrap gap-2 pt-0.5">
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
                      className="mote-glass-accent rounded-full px-4 py-1.5 text-xs font-medium cursor-pointer"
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
                          className="mote-glass-accent rounded-full px-4 py-1.5 text-xs font-medium cursor-pointer"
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
                            className="mote-glass-pill inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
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
                            className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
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
                        className="rounded-full border border-red-500/30 px-3.5 py-1.5 text-xs font-medium text-red-600 dark:text-red-400 hover:bg-red-500/8 cursor-pointer"
                      >
                        Disconnect
                      </button>
                    </>
                  )}
                </div>
              </div>

              {syncStatus?.enabled && (
                <div className="space-y-3 border-t border-[var(--mote-border)] pt-3.5">
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3.5 py-2.5 text-[11.5px] text-[var(--mote-muted)]">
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
                        className="mote-glass-pill rounded-full px-3 py-1 text-[11.5px] font-medium text-[var(--mote-fg)] disabled:opacity-50 cursor-pointer"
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
                        className="flex w-full items-center justify-between text-left text-xs font-medium cursor-pointer"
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
                              className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 text-xs outline-none"
                            />
                            <input
                              type="password"
                              value={confirmNewPassphrase}
                              onChange={(e) => setConfirmNewPassphrase(e.target.value)}
                              placeholder="Confirm new passphrase"
                              className="w-full rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-2 text-xs outline-none"
                            />
                          </div>
                          <div className="flex items-center justify-between gap-3 text-[11.5px] text-[var(--mote-muted)]">
                            <span>Also generate a new recovery key (invalidates the previous key)</span>
                            <PillSwitch
                              ariaLabel="Rotate recovery key"
                              checked={rotateRecovery}
                              onChange={setRotateRecovery}
                            />
                          </div>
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
                              className="mote-glass-accent rounded-full px-3.5 py-1.5 text-xs font-medium disabled:opacity-50 cursor-pointer"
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
                              className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs cursor-pointer"
                            >
                              Cancel
                            </button>
                          </div>
                        </div>
                      )}
                    </div>
                  )}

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
                            <span className="shrink-0 text-[10.5px] text-[var(--mote-muted)]">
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

            {/* Active Vault & Recent Vaults */}
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
              <div className="flex items-center justify-between gap-4 px-5 py-4">
                <div className="min-w-0">
                  <div className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Active Vault</div>
                  <div className="mt-0.5 truncate font-mono text-[11.5px] text-[var(--mote-muted)]">
                    {dataDir || '~/.mote'}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={async () => {
                    const chosen = await window.moteDesktop?.pickFolder('Choose Mote Vault Folder', dataDir);
                    if (chosen) await switchVault(chosen);
                  }}
                  className="mote-glass-pill inline-flex shrink-0 items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                >
                  <FolderOpen className="h-3.5 w-3.5" />
                  Switch Folder…
                </button>
              </div>

              {vaults && vaults.recent.length > 0 && (
                <div className="px-5 py-3.5">
                  <div className="mb-2 text-[11.5px] font-medium text-[var(--mote-muted)]">Recent vaults</div>
                  <div className="space-y-1">
                    {vaults.recent.map((v) => {
                      const isActive = v.path === dataDir;
                      return (
                        <button
                          key={v.path}
                          type="button"
                          onClick={() => void switchVault(v.path)}
                          className="flex w-full items-center justify-between rounded-xl px-2.5 py-2 text-left text-xs hover:bg-black/[0.03] dark:hover:bg-white/[0.05] cursor-pointer"
                        >
                          <div className="min-w-0">
                            <div className="truncate font-medium text-[var(--mote-fg)]">{v.name}</div>
                            <div className="truncate font-mono text-[11px] text-[var(--mote-muted)]">{v.path}</div>
                          </div>
                          {isActive && (
                            <span className="shrink-0 rounded-full bg-[var(--mote-accent-soft)] px-2.5 py-0.5 text-[10.5px] font-medium text-[var(--mote-accent)]">
                              Active
                            </span>
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>
              )}
            </div>

            {/* Backup & Import */}
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
              <div className="p-5">
                <h2 className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Workspace Archive (.zip)</h2>
                <p className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                  Full lossless backup of all notes, collections, canvases, folders, and attachments.
                </p>
                <div className="mt-3 flex flex-wrap gap-2">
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
                    className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                  >
                    <Download className="h-3.5 w-3.5" />
                    Export Workspace (.zip)
                  </button>

                  <label className="mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium">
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

              <div className="p-5">
                <h2 className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Import Markdown</h2>
                <p className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                  Copy-only import from Obsidian, Logseq, or plain Markdown folders. WikiLinks and nested subfolders are preserved without altering originals.
                </p>
                <div className="mt-3 flex flex-wrap gap-2">
                  <label
                    className={`mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium ${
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
                    className={`mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium ${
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
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                  >
                    Load Demo Notes
                  </button>
                </div>
              </div>
            </div>

            {/* Software Updates & About */}
            <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
              <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-4">
                <div>
                  <div className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Mote {version}</div>
                  <div className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                    {updateStatus?.last_checked_at
                      ? `Software Updates · Last checked ${formatRelativeTime(updateStatus.last_checked_at)}`
                      : 'Software Updates · Check GitHub Releases for new versions'}
                  </div>
                </div>
                <div className="flex flex-wrap items-center gap-2">
                  {updateStatus?.state === 'up_to_date' && (
                    <span className="inline-flex items-center gap-1 rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-[11.5px] font-medium text-emerald-600 dark:text-emerald-400">
                      <CheckCircle2 className="h-3 w-3" /> Up to date
                    </span>
                  )}
                  {updateStatus?.state === 'available' && updateStatus.latest_version && (
                    <span className="rounded-full bg-[var(--mote-accent-soft)] px-2.5 py-0.5 text-[11.5px] font-medium text-[var(--mote-accent)]">
                      Update available: {updateStatus.latest_version}
                    </span>
                  )}
                  {updateStatus?.state === 'ready' && (
                    <span className="rounded-full bg-emerald-500/15 px-2.5 py-0.5 text-[11.5px] font-medium text-emerald-600 dark:text-emerald-400">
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
                    className="mote-glass-pill inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium disabled:opacity-50 cursor-pointer"
                  >
                    <RefreshCw
                      className={`h-3.5 w-3.5 ${updateStatus?.state === 'checking' ? 'animate-spin' : ''}`}
                    />
                    {updateStatus?.state === 'checking' ? 'Checking…' : 'Check for Updates'}
                  </button>
                  <button
                    type="button"
                    onClick={() => window.dispatchEvent(new CustomEvent('mote:replay-onboarding'))}
                    className="mote-glass-pill rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
                  >
                    Replay welcome setup
                  </button>
                </div>
              </div>

              {(updateStatus?.state === 'error' ||
                updateStatus?.state === 'downloading' ||
                updateStatus?.state === 'available' ||
                updateStatus?.state === 'ready') && (
                <div className="space-y-2.5 px-5 py-3.5">
                  {updateStatus?.state === 'error' && updateStatus.error && (
                    <div className="rounded-xl border border-red-500/35 bg-red-500/10 px-3 py-2 text-xs text-red-600 dark:text-red-400">
                      {updateStatus.error}
                    </div>
                  )}
                  {updateStatus?.state === 'downloading' && (
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between text-[11.5px] text-[var(--mote-muted)]">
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
                            className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-3.5 py-1.5 text-xs font-medium cursor-pointer"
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
                            className="inline-flex items-center gap-1.5 rounded-full bg-emerald-600 px-3.5 py-1.5 text-xs font-medium text-white cursor-pointer"
                          >
                            Restart to Apply
                          </button>
                        )}
                        {updateStatus.release_url && (
                          <button
                            type="button"
                            onClick={() => void window.moteDesktop?.openExternalUrl(updateStatus.release_url!)}
                            className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            <ExternalLink className="h-3 w-3" /> Release page
                          </button>
                        )}
                        {updateStatus.release_notes && (
                          <button
                            type="button"
                            onClick={() => setShowReleaseNotes((v) => !v)}
                            className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            {showReleaseNotes ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}
                            Release notes
                          </button>
                        )}
                      </div>
                      {showReleaseNotes && updateStatus.release_notes && (
                        <pre className="max-h-48 overflow-y-auto whitespace-pre-wrap rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] p-3 font-sans text-[11.5px] leading-relaxed text-[var(--mote-fg)]">
                          {updateStatus.release_notes}
                        </pre>
                      )}
                    </div>
                  )}
                </div>
              )}

              <div className="flex items-center justify-between gap-4 px-5 py-3.5">
                <div>
                  <div className="text-[13px] font-medium text-[var(--mote-fg)]">Auto-check for updates</div>
                  <div className="text-[12px] text-[var(--mote-muted)]">
                    Check quietly on launch without interrupting your work
                  </div>
                </div>
                <PillSwitch
                  ariaLabel="Auto-check for updates"
                  checked={Boolean(desktopSettings.auto_check_updates)}
                  onChange={(v) => void updateDesktopSettings({ auto_check_updates: v })}
                />
              </div>
            </div>
          </div>
        )}

        {/* Tab 3: Shortcuts */}
        {tab === 'shortcuts' && (
          <div className="space-y-4">
            <div className="mote-card flex flex-wrap items-center justify-between gap-4 rounded-[22px] px-5 py-4">
              <div>
                <div className="text-[13.5px] font-semibold text-[var(--mote-fg)]">Global Quick Note Hotkey</div>
                <div className="mt-0.5 text-[12px] text-[var(--mote-muted)]">
                  Capture ideas from any application
                </div>
              </div>
              <div className="flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setRecordingHotkey(true)}
                  className={`min-w-[116px] rounded-full border px-3.5 py-1.5 font-mono text-xs font-medium cursor-pointer ${
                    recordingHotkey
                      ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                      : 'border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)] text-[var(--mote-fg)]'
                  }`}
                >
                  {recordingHotkey ? 'Press keys…' : desktopSettings.quicknote_hotkey || 'Disabled'}
                </button>
                {desktopSettings.quicknote_hotkey && (
                  <button
                    type="button"
                    onClick={() => void updateDesktopSettings({ quicknote_hotkey: '' })}
                    className="rounded-full px-2.5 py-1 text-xs text-[var(--mote-muted)] hover:text-red-500 cursor-pointer"
                  >
                    Clear
                  </button>
                )}
              </div>
            </div>

            {shortcutGroups.map((group) => (
              <div key={group.title} className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
                <div className="px-5 py-3 text-[12px] font-semibold text-[var(--mote-muted)]">{group.title}</div>
                {group.rows.map(([label, keys]) => (
                  <div key={label} className="flex items-center justify-between px-5 py-2.5 text-[12.5px]">
                    <span className="text-[var(--mote-fg)]">{label}</span>
                    <kbd className="rounded-lg border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-2 py-0.5 font-mono text-[11px] text-[var(--mote-muted)]">
                      {keys}
                    </kbd>
                  </div>
                ))}
              </div>
            ))}
          </div>
        )}

        {/* Tab 4: Trash */}
        {tab === 'trash' && (
          <div className="space-y-4 text-xs">
            <div className="flex items-center justify-between">
              <h2 className="text-[14px] font-semibold text-[var(--mote-fg)]">Trash ({trashTotal})</h2>
              {trashTotal > 0 && !confirmEmptyTrash && (
                <button
                  type="button"
                  onClick={() => setConfirmEmptyTrash(true)}
                  className="rounded-full bg-red-500/12 px-3.5 py-1.5 text-xs font-medium text-red-600 dark:text-red-400 hover:bg-red-500/18 cursor-pointer"
                >
                  Empty Trash
                </button>
              )}
            </div>

            {confirmEmptyTrash && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[18px] border border-red-500/35 bg-red-500/10 px-4 py-3">
                <span>Permanently delete all {trashTotal} items? This cannot be undone.</span>
                <div className="flex gap-2">
                  <button
                    type="button"
                    autoFocus
                    onClick={() => setConfirmEmptyTrash(false)}
                    className="mote-glass-pill rounded-full px-3 py-1 cursor-pointer"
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
                    className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer"
                  >
                    Delete Forever
                  </button>
                </div>
              </div>
            )}

            {confirmPermanentItem && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-[18px] border border-red-500/35 bg-red-500/10 px-4 py-3">
                <span>Permanently delete &ldquo;{confirmPermanentItem.label}&rdquo;? This cannot be undone.</span>
                <div className="flex gap-2">
                  <button
                    type="button"
                    autoFocus
                    onClick={() => setConfirmPermanentItem(null)}
                    className="mote-glass-pill rounded-full px-3 py-1 cursor-pointer"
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
                    className="rounded-full bg-red-600 px-3 py-1 font-medium text-white cursor-pointer"
                  >
                    Delete Permanently
                  </button>
                </div>
              </div>
            )}

            {trashTotal === 0 ? (
              <div className="mote-card flex flex-col items-center justify-center gap-2 rounded-[22px] py-16 text-center text-[var(--mote-muted)]">
                <div className="flex h-11 w-11 items-center justify-center rounded-full bg-zinc-500/10">
                  <Trash2 className="h-5 w-5 opacity-60" />
                </div>
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Trash is empty</div>
                <p className="text-[12px]">Items you delete stay here until you restore or remove them permanently.</p>
              </div>
            ) : (
              <div className="mote-card divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
                {trashedNotes.map((n) => (
                  <div key={n.id} className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-slate-500/12 text-slate-600 dark:text-slate-300">
                        <FileText className="h-3.5 w-3.5" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{n.title || 'Untitled'}</div>
                        <div className="text-[11px] text-[var(--mote-muted)]">
                          Note · deleted {formatRelativeTime(n.deleted_at)}
                        </div>
                      </div>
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
                        className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11.5px] font-medium cursor-pointer"
                      >
                        <RotateCcw className="h-3 w-3" /> Restore
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmPermanentItem({ kind: 'note', id: n.id, label: n.title || 'Untitled' })}
                        className="rounded-full px-2.5 py-1 text-[11.5px] text-red-600/85 hover:bg-red-500/10 hover:text-red-600 dark:text-red-400 cursor-pointer"
                      >
                        Delete permanently
                      </button>
                    </div>
                  </div>
                ))}

                {trashedFolders.map((f) => (
                  <div key={f.id} className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
                        <Folder className="h-3.5 w-3.5" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{f.name}</div>
                        <div className="text-[11px] text-[var(--mote-muted)]">Folder</div>
                      </div>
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
                        className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11.5px] font-medium cursor-pointer"
                      >
                        <RotateCcw className="h-3 w-3" /> Restore
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmPermanentItem({ kind: 'folder', id: f.id, label: f.name })}
                        className="rounded-full px-2.5 py-1 text-[11.5px] text-red-600/85 hover:bg-red-500/10 hover:text-red-600 dark:text-red-400 cursor-pointer"
                      >
                        Delete permanently
                      </button>
                    </div>
                  </div>
                ))}

                {trashedCollections.map((c) => (
                  <div key={c.id} className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-purple-500/12 text-purple-600 dark:text-purple-400">
                        <Layers className="h-3.5 w-3.5" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{c.name}</div>
                        <div className="text-[11px] text-[var(--mote-muted)]">Collection</div>
                      </div>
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
                        className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11.5px] font-medium cursor-pointer"
                      >
                        <RotateCcw className="h-3 w-3" /> Restore
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmPermanentItem({ kind: 'collection', id: c.id, label: c.name })}
                        className="rounded-full px-2.5 py-1 text-[11.5px] text-red-600/85 hover:bg-red-500/10 hover:text-red-600 dark:text-red-400 cursor-pointer"
                      >
                        Delete permanently
                      </button>
                    </div>
                  </div>
                ))}

                {trashedBoards.map((w) => (
                  <div key={w.id} className="flex items-center justify-between gap-3 px-4 py-3">
                    <div className="flex min-w-0 items-center gap-3">
                      <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-amber-500/12 text-amber-600 dark:text-amber-400">
                        <Shapes className="h-3.5 w-3.5" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{w.title}</div>
                        <div className="text-[11px] text-[var(--mote-muted)]">Canvas</div>
                      </div>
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
                        className="mote-glass-pill inline-flex items-center gap-1 rounded-full px-3 py-1 text-[11.5px] font-medium cursor-pointer"
                      >
                        <RotateCcw className="h-3 w-3" /> Restore
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmPermanentItem({ kind: 'whiteboard', id: w.id, label: w.title })}
                        className="rounded-full px-2.5 py-1 text-[11.5px] text-red-600/85 hover:bg-red-500/10 hover:text-red-600 dark:text-red-400 cursor-pointer"
                      >
                        Delete permanently
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
