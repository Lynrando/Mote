import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  ChevronRight,
  Code2,
  Copy,
  ExternalLink,
  Eye,
  EyeOff,
  FileText,
  Folder,
  FolderOpen,
  History,
  Layers,
  Lock,
  MoreHorizontal,
  Pencil,
  RotateCw,
  Shapes,
  Terminal,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { TopbarLeft } from '../components/TopbarSlot';
import { PillSwitch } from '../components/PillSwitch';
import { SegmentedGlassPill } from '../components/SegmentedGlassPill';
import { AlertDialog } from '../components/AlertDialog';
import { Collapsible } from '../components/Collapsible';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { KbdCap, ShortcutKeyGroups } from '../components/ShortcutKeycaps';
import type { SyncStatus, UpdateStatus } from '../types/mote';
import { formatRelativeTime, modKey } from '../utils/format';
import {
  DEFAULT_QUICKNOTE_HOTKEY,
  DEFAULT_SHORTCUTS,
  SHORTCUT_LABELS,
  type ShortcutActionId,
  buildUnifiedShortcutGroups,
  collectActiveShortcuts,
  compactHomePath,
  friendlySyncError,
  parseRecordedShortcut,
} from '../utils/shortcuts';

type LegacyTab = 'appearance' | 'workspace' | 'sync' | 'shortcuts' | 'trash' | 'data' | 'about' | 'sync-data';
type SettingsTab = 'appearance' | 'sync-data' | 'shortcuts' | 'trash';
type SyncAuthMode = null | 'setup' | 'unlock' | 'change_pass';

function normalizeTab(t?: LegacyTab): SettingsTab {
  if (t === 'shortcuts') return 'shortcuts';
  if (t === 'trash') return 'trash';
  if (t === 'workspace' || t === 'sync' || t === 'data' || t === 'about' || t === 'sync-data') return 'sync-data';
  return 'appearance';
}

/* -------------------------------------------------------------------------- */
/* Reusable MyGo 0.1.1 Button & Password Field Primitives                     */
/* -------------------------------------------------------------------------- */

const BTN_OUTLINE_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[10px] border border-[var(--mote-border-strong)] bg-white/75 px-[10px] text-[13px] font-medium text-[var(--mote-fg)] shadow-[0_1px_2px_rgba(15,28,56,0.05)] transition-[background-color,border-color,box-shadow,scale] hover:bg-white dark:bg-white/[0.06] dark:hover:bg-white/[0.11] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

const BTN_OUTLINE_XS =
  'inline-flex h-[24px] shrink-0 items-center justify-center gap-1 rounded-[8px] border border-[var(--mote-border-strong)] bg-white/75 px-[8px] text-[12px] font-medium text-[var(--mote-fg)] transition-[background-color,border-color,scale] hover:bg-white dark:bg-white/[0.06] dark:hover:bg-white/[0.11] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

const BTN_PRIMARY_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[8px] bg-[#171717] px-[12px] text-[13px] font-medium text-[#fafafa] transition-[filter,scale,opacity] hover:brightness-115 dark:bg-[#e5e5e5] dark:text-[#171717] dark:hover:brightness-95 active:scale-[0.965] disabled:opacity-50 cursor-pointer';

const BTN_GHOST_SM =
  'inline-flex h-[32px] shrink-0 items-center justify-center gap-1.5 rounded-[8px] px-[10px] text-[13px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

const BTN_GHOST_XS =
  'inline-flex h-[24px] shrink-0 items-center justify-center gap-1 rounded-[8px] px-[8px] text-[12px] font-medium text-[var(--mote-muted)] transition-[background-color,color,scale] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] active:scale-[0.965] disabled:opacity-50 cursor-pointer';

function PasswordField({
  value,
  onChange,
  placeholder,
  autoFocus,
  inputRef,
  onEnter,
  invalid,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder: string;
  autoFocus?: boolean;
  inputRef?: React.RefObject<HTMLInputElement | null>;
  onEnter?: () => void;
  invalid?: boolean;
}) {
  const [visible, setVisible] = useState(false);
  return (
    <div
      className={`mote-field relative flex h-[32px] w-full items-center rounded-[8px] ${
        invalid ? 'mote-field-invalid' : ''
      }`}
    >
      <input
        ref={inputRef}
        autoFocus={autoFocus}
        type={visible ? 'text' : 'password'}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && onEnter) {
            e.preventDefault();
            onEnter();
          }
        }}
        placeholder={placeholder}
        className="h-full min-w-0 flex-1 bg-transparent pl-[10px] pr-[30px] text-[12.5px] text-[var(--mote-fg)] placeholder:text-[var(--mote-placeholder)] outline-none"
      />
      <button
        type="button"
        tabIndex={-1}
        aria-label={visible ? 'Hide passphrase' : 'Show passphrase'}
        onClick={() => setVisible((v) => !v)}
        className="absolute right-[5px] inline-flex h-[22px] w-[22px] items-center justify-center rounded-[6px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
      >
        {visible ? <EyeOff className="h-[13px] w-[13px]" /> : <Eye className="h-[13px] w-[13px]" />}
      </button>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* 1:1 MyGo Appearance Preview Cards (56%->44% diagonal split, no checkmark)  */
/* -------------------------------------------------------------------------- */

function MiniWindowThemePreview({ mode }: { mode: 'system' | 'light' | 'dark' }) {
  const renderDesktopMock = (dark: boolean) => (
    <div
      className={`absolute inset-0 flex gap-[5px] p-[7px] ${
        dark
          ? 'bg-gradient-to-br from-[#0e1526] via-[#121928] to-[#1a1628]'
          : 'bg-gradient-to-br from-[#eef4fc] via-[#f4f7fc] to-[#f7eff9]'
      }`}
    >
      <div
        className={`flex w-[32%] flex-col gap-[4px] rounded-[6px] p-[5px] ${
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

      <div className="flex flex-1 flex-col gap-[5px] pt-[2px]">
        <div className="flex items-center justify-between">
          <div className={`h-[7px] w-[42%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
          <div className={`h-[7px] w-[22%] rounded-full ${dark ? 'bg-white/12' : 'bg-white/80'}`} />
        </div>
        <div
          className={`flex flex-1 flex-col gap-[4.5px] rounded-[6px] p-[7px] ${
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
    <div className="relative h-[104px] w-full overflow-hidden rounded-[8px] border-[0.75px] border-black/10 dark:border-white/12">
      {mode === 'system' ? (
        <>
          {renderDesktopMock(false)}
          <div
            className="absolute inset-0"
            style={{ clipPath: 'polygon(56% 0, 100% 0, 100% 100%, 44% 100%)' }}
          >
            {renderDesktopMock(true)}
          </div>
          <svg aria-hidden viewBox="0 0 100 100" preserveAspectRatio="none" className="pointer-events-none absolute inset-0 h-full w-full">
            <line x1="56" y1="0" x2="44" y2="100" stroke="rgba(148,163,184,0.45)" strokeWidth="0.9" vectorEffect="non-scaling-stroke" />
          </svg>
        </>
      ) : (
        renderDesktopMock(mode === 'dark')
      )}
    </div>
  );
}

function MiniWindowWidthPreview({ width }: { width: 'standard' | 'wide' | 'full' }) {
  const colPct = width === 'standard' ? 'w-[46%]' : width === 'wide' ? 'w-[72%]' : 'w-[88%]';
  const showGuides = width !== 'full';
  return (
    <div className="relative flex h-[104px] w-full flex-col overflow-hidden rounded-[8px] border-[0.75px] border-[var(--mote-border)] bg-[var(--mote-surface-solid)]">
      {/* Subtle window header bar */}
      <div className="flex h-[16px] shrink-0 items-center gap-[3px] border-b border-[var(--mote-border)]/70 px-[7px]">
        <span className="h-[4px] w-[4px] rounded-full bg-[#ff5f57]/80" />
        <span className="h-[4px] w-[4px] rounded-full bg-[#febc2e]/80" />
        <span className="h-[4px] w-[4px] rounded-full bg-[#28c840]/80" />
      </div>
      <div className="relative flex flex-1 flex-col items-center justify-center px-2 py-2">
        <div
          className={`flex h-full flex-col justify-center gap-[4.5px] transition-[width] duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-spring)] ${colPct} ${
            showGuides ? 'border-x border-dashed border-[var(--mote-border)]/80 px-[6px]' : 'px-[4px]'
          }`}
        >
          <div className="h-[5px] w-[52%] rounded-full bg-[var(--mote-fg)]/35" />
          <div className="h-[3px] w-full rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3px] w-[92%] rounded-full bg-[var(--mote-fg)]/16" />
          <div className="h-[3px] w-[78%] rounded-full bg-[var(--mote-fg)]/14" />
          <div className="mt-[2px] flex h-[14px] w-full items-center gap-[4px] rounded-[4px] border border-[var(--mote-accent)]/25 bg-[var(--mote-accent-soft)]/70 px-[4px]">
            <span className="h-[7px] w-[2px] rounded-full bg-[var(--mote-accent)]" />
            <span className="h-[2.5px] w-[62%] rounded-full bg-[var(--mote-accent)]/55" />
          </div>
        </div>
      </div>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Developer Snippet Box                                                      */
/* -------------------------------------------------------------------------- */

function DevSnippetBox({
  label,
  code,
  onCopied,
}: {
  label: string;
  code: string;
  onCopied: () => void;
}) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="space-y-[5px]">
      <div className="flex items-center justify-between gap-2">
        <span className="text-[11.5px] font-medium text-[var(--mote-muted)]">{label}</span>
        <button
          type="button"
          onClick={async () => {
            await navigator.clipboard.writeText(code);
            setCopied(true);
            onCopied();
            window.setTimeout(() => setCopied(false), 1500);
          }}
          className={`${BTN_GHOST_XS} ${copied ? '!text-emerald-600 dark:!text-emerald-400' : ''}`}
        >
          {copied ? <Check key="check" className="mote-icon-pop h-3 w-3 text-emerald-500" /> : <Copy key="copy" className="h-3 w-3" />}
          <span>{copied ? 'Copied' : 'Copy'}</span>
        </button>
      </div>
      <pre className="m-0 overflow-x-auto rounded-[12px] border-[0.75px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[9px] font-mono text-[11.5px] leading-[17px] text-[var(--mote-fg)] select-all">
        {code}
      </pre>
    </div>
  );
}

/* -------------------------------------------------------------------------- */
/* Main SettingsView (1:1 backup/mygo-0.1.1:internal/ui/shell/settings_view)  */
/* -------------------------------------------------------------------------- */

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
    relayStatus,
    dataDir,
    version,
    updatePrefs,
    updateDesktopSettings,
    switchVault,
    refreshWorkspace,
    refreshRelayStatus,
    navigate,
    goBack,
    pushToast,
  } = useWorkspace();

  const [tab, setTab] = useState<SettingsTab>(() => normalizeTab(initialTab));
  useEffect(() => {
    setTab(normalizeTab(initialTab));
  }, [initialTab]);

  // Header scroll-fade via direct DOM ref (zero React re-renders while scrolling Settings!)
  const headerRowRef = useRef<HTMLDivElement | null>(null);

  // Sync folder state
  const [syncStatus, setSyncStatus] = useState<SyncStatus | null>(null);
  const [syncAuthMode, setSyncAuthMode] = useState<SyncAuthMode>(null);
  const [syncTargetDir, setSyncTargetDir] = useState('');
  const [syncIsSwitching, setSyncIsSwitching] = useState(false);
  const [syncMenuOpen, setSyncMenuOpen] = useState(false);
  const [syncBusy, setSyncBusy] = useState(false);
  const [syncAuthError, setSyncAuthError] = useState('');
  const [pass1, setPass1] = useState('');
  const [pass2, setPass2] = useState('');
  const [rotateRecovery, setRotateRecovery] = useState(false);
  const [conflictsDismissed, setConflictsDismissed] = useState(false);
  const [confirmDisconnectSync, setConfirmDisconnectSync] = useState(false);
  const [relayBusy, setRelayBusy] = useState(false);
  const syncMenuRef = useRef<HTMLDivElement | null>(null);
  const pass2Ref = useRef<HTMLInputElement | null>(null);

  // Recent vaults local list (syncs with context + immediate removal feedback)
  const [recentVaults, setRecentVaults] = useState(vaults?.recent || []);
  useEffect(() => {
    setRecentVaults(vaults?.recent || []);
  }, [vaults?.recent]);

  // Developer tools disclosure
  const [devToolsOpen, setDevToolsOpen] = useState(false);

  // Markdown import busy state
  const [importingMd, setImportingMd] = useState(false);

  // Software updater state
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [restartingUpdate, setRestartingUpdate] = useState(false);

  // Shortcuts recording state (supports editing Quick Note and all in-app shortcuts)
  const [recordingShortcutId, setRecordingShortcutId] = useState<ShortcutActionId | null>(null);
  const [hotkeyError, setHotkeyError] = useState<{ id: ShortcutActionId; message: string } | null>(null);
  const hotkeyBoxRefs = useRef<Record<string, HTMLDivElement | null>>({});

  const saveShortcutBinding = async (id: ShortcutActionId, nextAcc: string, verb: 'updated' | 'disabled' | 'reset') => {
    const label = SHORTCUT_LABELS[id];
    if (id === 'quick_note') {
      await updateDesktopSettings({ quicknote_hotkey: nextAcc });
    } else {
      const nextMap: Record<string, string> = { ...(prefs.shortcuts || {}) };
      if (nextAcc === DEFAULT_SHORTCUTS[id]) {
        delete nextMap[id];
      } else {
        nextMap[id] = nextAcc;
      }
      await updatePrefs({ shortcuts: nextMap });
    }
    pushToast({
      kind: verb === 'disabled' ? 'info' : 'success',
      message:
        verb === 'disabled'
          ? `${label} shortcut disabled`
          : verb === 'reset'
            ? `${label} reset to default`
            : `${label} shortcut updated`,
    });
  };

  // Trash confirmation AlertDialogs
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [confirmPermanentItem, setConfirmPermanentItem] = useState<{
    kind: 'note' | 'folder' | 'collection' | 'whiteboard';
    id: string;
    label: string;
  } | null>(null);
  const [trashBusy, setTrashBusy] = useState(false);

  const loadSyncStatus = async () => {
    try {
      const st = await api.getSyncStatus();
      setSyncStatus(st);
    } catch {
      // ignore
    }
  };

  useEffect(() => {
    void loadSyncStatus();
    void refreshRelayStatus();
    void api
      .getUpdateStatus()
      .then((st) => setUpdateStatus(st))
      .catch(() => {});
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [api]);

  // Poll update download progress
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

  // Click-outside for Sync ⋯ menu and active shortcut recording box
  useEffect(() => {
    if (!syncMenuOpen && !recordingShortcutId) return;
    const onDown = (e: MouseEvent) => {
      if (syncMenuOpen && syncMenuRef.current && !syncMenuRef.current.contains(e.target as Node)) {
        setSyncMenuOpen(false);
      }
      if (recordingShortcutId) {
        const box = hotkeyBoxRefs.current[recordingShortcutId];
        if (!box || !box.contains(e.target as Node)) {
          setRecordingShortcutId(null);
          setHotkeyError(null);
        }
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [recordingShortcutId, syncMenuOpen]);

  // Unified click-to-record handler for Quick Note and all in-app shortcuts
  useEffect(() => {
    if (!recordingShortcutId) return;
    const activeBindings = collectActiveShortcuts(prefs.shortcuts, desktopSettings.quicknote_hotkey);
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      const res = parseRecordedShortcut(e, { editingId: recordingShortcutId, activeBindings });
      if (res.action === 'ignore') return;
      if (res.action === 'cancel') {
        setRecordingShortcutId(null);
        setHotkeyError(null);
        return;
      }
      if (res.action === 'clear') {
        const targetId = recordingShortcutId;
        setRecordingShortcutId(null);
        setHotkeyError(null);
        void saveShortcutBinding(targetId, '', 'disabled');
        return;
      }
      if (res.action === 'error') {
        setHotkeyError({ id: recordingShortcutId, message: res.error || 'Invalid shortcut' });
        return;
      }
      if (res.action === 'commit' && res.accelerator) {
        const targetId = recordingShortcutId;
        setRecordingShortcutId(null);
        setHotkeyError(null);
        void saveShortcutBinding(targetId, res.accelerator, 'updated');
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [desktopSettings.quicknote_hotkey, prefs.shortcuts, recordingShortcutId]);

  // Layered Esc dismissal (1:1 settings_view.go:90-123)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (confirmDisconnectSync || confirmEmptyTrash || confirmPermanentItem) return;
      if (recordingShortcutId) return; // handled in capture listener above
      if (syncMenuOpen) {
        e.preventDefault();
        setSyncMenuOpen(false);
        return;
      }
      if (syncAuthMode) {
        e.preventDefault();
        setSyncAuthMode(null);
        setSyncAuthError('');
        setPass1('');
        setPass2('');
        setRotateRecovery(false);
        return;
      }
      e.preventDefault();
      goBack();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [confirmDisconnectSync, confirmEmptyTrash, confirmPermanentItem, goBack, recordingShortcutId, syncAuthMode, syncMenuOpen]);

  const pendingRecoveryKey = (syncStatus?.pending_recovery_key || syncStatus?.recovery_key || '').trim();
  const lastSyncedAt = syncStatus?.last_synced_at || syncStatus?.last_sync_at || 0;

  const conflictNotes = useMemo(
    () =>
      (workspace?.notes || []).filter(
        (n) => !n.deleted_at && /\bconflict\b/i.test(n.title || ''),
      ),
    [workspace?.notes],
  );

  const isElectronHost = Boolean(typeof window !== 'undefined' && window.moteDesktop?.isElectron);
  const showPeerRelay = isElectronHost && Boolean(relayStatus?.enabled);

  // Sync & Data attention dot (1:1 settings_view.go:354-367)
  const syncTabDotClass = useMemo(() => {
    if (syncStatus?.enabled && syncStatus.last_error) return 'bg-[var(--mote-danger)]';
    if (showPeerRelay && relayStatus?.last_error) return 'bg-[var(--mote-danger)]';
    if ((syncStatus?.enabled && syncStatus.locked) || pendingRecoveryKey) return 'bg-amber-500';
    if (updateStatus?.state === 'available' || updateStatus?.state === 'ready') return 'bg-[var(--mote-accent)]';
    return '';
  }, [pendingRecoveryKey, relayStatus?.last_error, showPeerRelay, syncStatus?.enabled, syncStatus?.last_error, syncStatus?.locked, updateStatus?.state]);

  const resetSyncAuth = () => {
    setSyncAuthMode(null);
    setSyncTargetDir('');
    setSyncIsSwitching(false);
    setSyncAuthError('');
    setPass1('');
    setPass2('');
    setRotateRecovery(false);
  };

  const handleChooseSyncFolder = async () => {
    const chosen = await window.moteDesktop?.pickFolder(
      syncStatus?.enabled ? 'Change Sync Folder' : 'Choose Sync Folder',
      syncStatus?.sync_dir || undefined,
    );
    if (!chosen) return;
    setSyncBusy(true);
    setSyncAuthError('');
    try {
      const insp = await api.inspectSyncFolder(chosen);
      if (insp.state === 'invalid') {
        pushToast({
          kind: 'error',
          message: insp.error || 'Choose an empty folder or an existing encrypted Mote sync folder.',
        });
        return;
      }
      if (insp.state === 'unlocked') {
        const resp = await api.putSyncConfig({ enabled: true, sync_dir: chosen });
        setSyncStatus(resp.status);
        resetSyncAuth();
        await Promise.all([refreshWorkspace(), refreshRelayStatus()]);
        pushToast({ kind: 'success', message: 'Connected to encrypted sync folder' });
        return;
      }
      setSyncTargetDir(chosen);
      setSyncIsSwitching(true);
      setPass1('');
      setPass2('');
      setSyncAuthMode(insp.state === 'locked' ? 'unlock' : 'setup');
    } catch (err) {
      pushToast({ kind: 'error', message: friendlySyncError(err instanceof Error ? err.message : String(err)) });
    } finally {
      setSyncBusy(false);
    }
  };

  const handleSubmitSetup = async () => {
    if (pass1.length < 8) {
      setSyncAuthError('Passphrase must be at least 8 characters.');
      return;
    }
    if (pass1 !== pass2) {
      setSyncAuthError('Passphrases do not match.');
      return;
    }
    setSyncBusy(true);
    setSyncAuthError('');
    try {
      const resp = await api.putSyncConfig({
        enabled: true,
        sync_dir: syncTargetDir,
        passphrase: pass1,
        credential_kind: 'passphrase',
      });
      setSyncStatus({
        ...resp.status,
        pending_recovery_key: resp.recovery_key || resp.status.pending_recovery_key,
      });
      resetSyncAuth();
      await Promise.all([refreshWorkspace(), refreshRelayStatus()]);
      pushToast({ kind: 'success', message: 'Encrypted sync enabled' });
    } catch (err) {
      setSyncAuthError(friendlySyncError(err instanceof Error ? err.message : String(err)));
    } finally {
      setSyncBusy(false);
    }
  };

  const handleSubmitUnlock = async () => {
    const secret = pass1.trim();
    if (!secret) {
      setSyncAuthError('Enter your passphrase or recovery key.');
      return;
    }
    setSyncBusy(true);
    setSyncAuthError('');
    try {
      if (syncIsSwitching && syncTargetDir) {
        const resp = await api.putSyncConfig({
          enabled: true,
          sync_dir: syncTargetDir,
          passphrase: secret,
          credential_kind: 'auto',
        });
        setSyncStatus(resp.status);
      } else {
        const resp = await api.syncUnlock(secret, 'auto');
        setSyncStatus(resp.status);
      }
      resetSyncAuth();
      await Promise.all([refreshWorkspace(), refreshRelayStatus()]);
      pushToast({ kind: 'success', message: 'Sync unlocked' });
    } catch (err) {
      setSyncAuthError(friendlySyncError(err instanceof Error ? err.message : String(err)));
    } finally {
      setSyncBusy(false);
    }
  };

  const handleSubmitChangePass = async () => {
    if (pass1.length < 8) {
      setSyncAuthError('Passphrase must be at least 8 characters.');
      return;
    }
    if (pass1 !== pass2) {
      setSyncAuthError('Passphrases do not match.');
      return;
    }
    setSyncBusy(true);
    setSyncAuthError('');
    try {
      const resp = await api.changeSyncPassphrase(pass1, rotateRecovery);
      setSyncStatus({
        ...resp.status,
        pending_recovery_key: resp.recovery_key || resp.status.pending_recovery_key,
      });
      resetSyncAuth();
      pushToast({
        kind: 'success',
        message: resp.recovery_key ? 'Passphrase updated and recovery key rotated' : 'Sync passphrase updated',
      });
    } catch (err) {
      setSyncAuthError(friendlySyncError(err instanceof Error ? err.message : String(err)));
    } finally {
      setSyncBusy(false);
    }
  };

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

  // Trash items (unified with deleted_at timestamps for all 4 entity kinds)
  const trashedItems = useMemo(() => {
    const out: Array<{
      kind: 'note' | 'folder' | 'collection' | 'whiteboard';
      id: string;
      label: string;
      kindLabel: string;
      deletedAt: number;
    }> = [];
    for (const n of workspace?.notes || []) {
      if (n.deleted_at && !n.effective_hidden) {
        out.push({ kind: 'note', id: n.id, label: n.title || 'Untitled', kindLabel: 'Note', deletedAt: n.deleted_at });
      }
    }
    const seenWb = new Set<string>();
    for (const w of [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])]) {
      if (!w.deleted_at || w.hidden_at || seenWb.has(w.id)) continue;
      seenWb.add(w.id);
      out.push({ kind: 'whiteboard', id: w.id, label: w.title || 'Untitled Canvas', kindLabel: 'Canvas', deletedAt: w.deleted_at });
    }
    for (const d of workspace?.databases || []) {
      if (d.deleted_at && !d.hidden_at) {
        out.push({ kind: 'collection', id: d.id, label: d.name || 'Untitled Collection', kindLabel: 'Collection', deletedAt: d.deleted_at });
      }
    }
    for (const f of workspace?.folders || []) {
      if (f.deleted_at && !f.effective_hidden) {
        out.push({ kind: 'folder', id: f.id, label: f.name || 'Untitled Folder', kindLabel: 'Folder', deletedAt: f.deleted_at });
      }
    }
    out.sort((a, b) => b.deletedAt - a.deletedAt);
    return out;
  }, [workspace]);

  const trashTotal = trashedItems.length;

  const shortcutGroups = useMemo(
    () => buildUnifiedShortcutGroups(desktopSettings.quicknote_hotkey, prefs.shortcuts),
    [desktopSettings.quicknote_hotkey, prefs.shortcuts],
  );
  const hasAnyCustomShortcut = useMemo(
    () => shortcutGroups.some((g) => g.rows.some((r) => r.isCustom)),
    [shortcutGroups],
  );

  // Sync status pill & detail text
  const syncPill = useMemo(() => {
    if (!syncStatus?.enabled) return null;
    if (syncStatus.locked) {
      return { dot: 'bg-amber-500', iconCls: 'text-amber-600 dark:text-amber-400', label: 'Locked' };
    }
    if (syncStatus.last_error || syncStatus.state === 'error') {
      return { dot: 'bg-[var(--mote-danger)]', iconCls: 'text-[var(--mote-muted)]', label: 'Sync error' };
    }
    if (syncStatus.state === 'syncing') {
      return { dot: 'bg-[var(--mote-accent)]', iconCls: 'text-[var(--mote-muted)]', label: 'Syncing…' };
    }
    return { dot: 'bg-emerald-500', iconCls: 'text-[var(--mote-muted)]', label: 'Encrypted' };
  }, [syncStatus]);

  const syncInlineDetail = useMemo(() => {
    if (!syncStatus?.enabled || syncStatus.locked) return '';
    if (syncStatus.state === 'syncing') return 'Syncing…';
    if ((syncStatus.pending_ops || 0) > 0) {
      const n = syncStatus.pending_ops || 0;
      return `${n} pending ${n === 1 ? 'change' : 'changes'}`;
    }
    if (lastSyncedAt) return `Synced ${formatRelativeTime(lastSyncedAt)}`;
    return '';
  }, [lastSyncedAt, syncStatus]);

  const relayPill = useMemo(() => {
    if (!showPeerRelay || !relayStatus) return null;
    if (relayStatus.last_error || relayStatus.state === 'error') {
      return { dot: 'bg-[var(--mote-danger)]', label: 'Sync error' };
    }
    if (relayStatus.state === 'syncing' || relayBusy) {
      return { dot: 'bg-[var(--mote-accent)]', label: 'Syncing…' };
    }
    return { dot: 'bg-emerald-500', label: 'Connected' };
  }, [relayBusy, relayStatus, showPeerRelay]);

  const relayInlineDetail = useMemo(() => {
    if (!showPeerRelay || !relayStatus) return '';
    if (relayStatus.state === 'syncing' || relayBusy) return 'Syncing…';
    if ((relayStatus.pending_ops || 0) > 0) {
      const n = relayStatus.pending_ops || 0;
      return `${n} pending ${n === 1 ? 'change' : 'changes'}`;
    }
    if (relayStatus.last_sync_at) return `Synced ${formatRelativeTime(relayStatus.last_sync_at)}`;
    return '';
  }, [relayBusy, relayStatus, showPeerRelay]);

  const activeSyncUnlockVisible = Boolean(
    syncAuthMode === 'unlock' || (syncStatus?.enabled && syncStatus.locked && !syncAuthMode),
  );

  const tabs: Array<{ id: SettingsTab; label: string; count?: number; dotClass?: string }> = [
    { id: 'appearance', label: 'Appearance' },
    { id: 'sync-data', label: 'Sync & Data', dotClass: syncTabDotClass },
    { id: 'shortcuts', label: 'Shortcuts' },
    { id: 'trash', label: 'Trash', count: trashTotal },
  ];

  const mcpHttpUrl = `${api.getBaseUrl()}/mcp`;

  return (
    <div
      data-mote-scroll="primary"
      onScroll={(e) => {
        const el = headerRowRef.current;
        if (!el) return;
        const y = e.currentTarget.scrollTop;
        const op = Math.max(0, Math.min(1, 1 - (y - 2) / 24));
        el.style.opacity = String(op);
        el.style.pointerEvents = op < 0.15 ? 'none' : 'auto';
      }}
      className={`h-full overflow-y-auto px-[32px] pb-[36px] ${useGlobalTopbar ? 'pt-[80px]' : 'pt-6'}`}
    >
      {/* 1:1 mygo-0.1.1 Settings Topbar: single left pill `← Back | Settings`, zero right pill */}
      <TopbarLeft enabled={useGlobalTopbar}>
        <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-[4px] rounded-full px-[6px] text-[12.5px]">
          <button
            type="button"
            title="Back to workspace (Esc)"
            onClick={() => goBack()}
            className="inline-flex h-[24px] items-center gap-1 rounded-full px-[8px] text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ArrowLeft className="h-[12px] w-[12px]" />
            <span>Back</span>
          </button>
          <span className="h-[14px] w-[0.75px] bg-[var(--mote-border-strong)]" />
          <span className="pr-[8px] pl-[4px] font-semibold text-[var(--mote-fg)]">Settings</span>
        </div>
      </TopbarLeft>

      <div className="mx-auto max-w-[780px]">
        {/* Scroll-fading Header Row: Title Left + 4-Tab Sliding Liquid Glass Pill Bar Right */}
        <div
          ref={headerRowRef}
          className="mb-[18px] flex flex-wrap items-center justify-between gap-[16px]"
        >
          <h1 className="text-[24px] font-bold leading-[30px] tracking-[-0.02em] text-[var(--mote-fg)]">Settings</h1>

          <SegmentedGlassPill
            ariaLabel="Settings sections"
            value={tab}
            onChange={(next) => setTab(next)}
            heightClass="h-[36px]"
            defaultButtonClass="gap-[5px] px-[14px] text-[12px]"
            activeTextClass="font-medium text-[var(--mote-fg)]"
            inactiveTextClass="font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
            options={tabs.map((t) => ({
              id: t.id,
              label: (
                <>
                  <span>{t.label}</span>
                  {t.dotClass && <span className={`h-[6px] w-[6px] rounded-full ${t.dotClass}`} />}
                  {typeof t.count === 'number' && t.count > 0 && (
                    <span className="text-[10.5px] tabular-nums text-[var(--mote-muted)]">{t.count}</span>
                  )}
                </>
              ),
            }))}
          />
        </div>

        {/* ================================================================ */}
        {/* TAB 1: APPEARANCE — ONE single unified card, 4 sections (1:1)    */}
        {/* ================================================================ */}
        {tab === 'appearance' && (
          <div key="appearance" className="mote-card mote-view-in divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
            {/* Section 1: Theme (NO subtitle, NO checkmark circle) */}
            <div className="space-y-[10px] px-[20px] py-[13px]">
              <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Theme</div>
              <div className="grid grid-cols-3 gap-[14px]">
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
                      className={`flex flex-col items-center gap-[7px] rounded-[14px] border-[1.5px] p-[6px] transition-[scale,border-color,background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] active:scale-[0.975] cursor-pointer ${
                        selected
                          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] shadow-[0_0_0_2.5px_rgba(0,122,255,0.20)]'
                          : 'border-white/70 bg-[var(--mote-surface-subtle)] shadow-[0_0_0_0px_rgba(0,122,255,0)] hover:border-[var(--mote-border-strong)] dark:border-white/14'
                      }`}
                    >
                      <MiniWindowThemePreview mode={mode} />
                      <span
                        className={`text-[12px] leading-[16px] ${
                          selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)]'
                        }`}
                      >
                        {label}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Section 2: Page width (inline subtitle, NO checkmark circle) */}
            <div className="space-y-[10px] px-[20px] py-[13px]">
              <div className="flex items-baseline gap-[8px]">
                <span className="text-[13.5px] font-medium text-[var(--mote-fg)]">Page width</span>
                <span className="text-[12px] text-[var(--mote-muted)]">Default for new notes</span>
              </div>
              <div className="grid grid-cols-3 gap-[14px]">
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
                      className={`flex flex-col items-center gap-[7px] rounded-[14px] border-[1.5px] p-[6px] transition-[scale,border-color,background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-spring)] active:scale-[0.975] cursor-pointer ${
                        selected
                          ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] shadow-[0_0_0_2.5px_rgba(0,122,255,0.20)]'
                          : 'border-white/70 bg-[var(--mote-surface-subtle)] shadow-[0_0_0_0px_rgba(0,122,255,0)] hover:border-[var(--mote-border-strong)] dark:border-white/14'
                      }`}
                    >
                      <MiniWindowWidthPreview width={w} />
                      <span
                        className={`text-[12px] leading-[16px] ${
                          selected ? 'font-semibold text-[var(--mote-fg)]' : 'font-medium text-[var(--mote-muted)]'
                        }`}
                      >
                        {label}
                      </span>
                    </button>
                  );
                })}
              </div>
            </div>

            {/* Section 3: Text size */}
            <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
              <div className="space-y-[3px]">
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Text size</div>
                <div className="text-[11.5px] text-[var(--mote-muted)]">
                  Adjust interface controls and sidebar scale.
                </div>
              </div>
              <SegmentedGlassPill
                ariaLabel="Text size"
                surfaceClassName="border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)]"
                heightClass="h-[32px]"
                defaultButtonClass="px-[12px] text-[12px]"
                inactiveTextClass="font-medium text-[var(--mote-muted)] hover:text-[var(--mote-fg)]"
                value={prefs.ui_font_scale || 'default'}
                onChange={(sz) => void updatePrefs({ ui_font_scale: sz })}
                options={[
                  { id: 'small', label: 'Small' },
                  { id: 'default', label: 'Default' },
                  { id: 'large', label: 'Large' },
                ]}
              />
            </div>
          </div>
        )}

        {/* ================================================================ */}
        {/* TAB 2: SYNC & DATA — ONE single unified card, 8 sections (1:1)   */}
        {/* ================================================================ */}
        {tab === 'sync-data' && (
          <div key="sync-data" className="mote-card mote-view-in divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
            {/* Section 1: Sync folder (calm progressive disclosure — 1:1 mygo-0.1.1) */}
            <div className="space-y-[10px] px-[20px] py-[14px]">
              <div className="flex items-center justify-between gap-[16px]">
                <div className="min-w-0 flex-1 space-y-[4px]">
                  <div className="flex items-center gap-[8px]">
                    <span className="text-[13.5px] font-medium text-[var(--mote-fg)]">Sync folder</span>
                    {syncPill && (
                      <span className="inline-flex h-[20px] items-center gap-[5px] rounded-full border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[8px] text-[11px] font-medium text-[var(--mote-muted)]">
                        <span className={`h-[6px] w-[6px] rounded-full ${syncPill.dot}`} />
                        <Lock className={`h-[10.5px] w-[10.5px] ${syncPill.iconCls}`} />
                        <span>{syncPill.label}</span>
                      </span>
                    )}
                  </div>

                  {syncStatus?.enabled ? (
                    <div className="flex flex-wrap items-center gap-[6px] text-[11.5px] text-[var(--mote-muted)]">
                      <button
                        type="button"
                        title="Reveal in Finder"
                        onClick={() => syncStatus.sync_dir && void window.moteDesktop?.showItemInFolder(syncStatus.sync_dir)}
                        className="inline-flex max-w-full items-center gap-1 rounded-[6px] py-[1px] pr-[6px] font-mono text-[11.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <Folder className="h-[12px] w-[12px] shrink-0" />
                        <span className="truncate">{compactHomePath(syncStatus.sync_dir)}</span>
                      </button>
                      {syncInlineDetail && (
                        <>
                          <span className="opacity-50">·</span>
                          <span>{syncInlineDetail}</span>
                        </>
                      )}
                    </div>
                  ) : (
                    <div className="text-[12px] text-[var(--mote-muted)]">
                      End-to-end encrypted sync via Google Drive, iCloud, or any folder.
                    </div>
                  )}
                </div>

                {/* Right controls by state */}
                <div className="flex shrink-0 items-center gap-[6px]">
                  {!syncStatus?.enabled ? (
                    <button
                      type="button"
                      disabled={syncBusy}
                      onClick={() => void handleChooseSyncFolder()}
                      className={BTN_OUTLINE_SM}
                    >
                      Choose…
                    </button>
                  ) : syncStatus.locked ? (
                    <>
                      <button
                        type="button"
                        disabled={syncBusy}
                        onClick={() => void handleChooseSyncFolder()}
                        className={BTN_OUTLINE_SM}
                      >
                        Change…
                      </button>
                      <button
                        type="button"
                        disabled={syncBusy}
                        onClick={() => setConfirmDisconnectSync(true)}
                        className={BTN_GHOST_SM}
                      >
                        Disconnect
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        type="button"
                        disabled={syncBusy}
                        onClick={() => void handleChooseSyncFolder()}
                        className={BTN_OUTLINE_SM}
                      >
                        Change…
                      </button>
                      <div ref={syncMenuRef} className="relative">
                        <button
                          type="button"
                          title="Sync options"
                          aria-label="Sync options"
                          onClick={() => setSyncMenuOpen((v) => !v)}
                          className={`inline-flex h-[32px] w-[32px] items-center justify-center rounded-[10px] text-[var(--mote-muted)] transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer ${
                            syncMenuOpen ? 'bg-[var(--mote-wash-active)] text-[var(--mote-fg)]' : ''
                          }`}
                        >
                          <MoreHorizontal className="h-[16px] w-[16px]" />
                        </button>
                        <AnimatedOverlay
                          open={syncMenuOpen}
                          variant="pop-in"
                          className="mote-glass-popover absolute right-0 top-full z-50 mt-1.5 w-[224px] rounded-[18px] p-[4px] text-[13px]"
                        >
                            <button
                              type="button"
                              onClick={async () => {
                                setSyncMenuOpen(false);
                                setSyncBusy(true);
                                try {
                                  const resp = await api.syncNow();
                                  setSyncStatus(resp.status);
                                  await refreshWorkspace();
                                  pushToast({ kind: 'success', message: 'Sync completed' });
                                } catch (err) {
                                  pushToast({ kind: 'error', message: friendlySyncError(err instanceof Error ? err.message : String(err)) });
                                } finally {
                                  setSyncBusy(false);
                                }
                              }}
                              className="flex h-[32px] w-full items-center gap-2.5 rounded-[10px] px-2.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                            >
                              <RotateCw className="h-[14px] w-[14px] text-[var(--mote-muted)]" />
                              <span>Sync now</span>
                            </button>
                            <button
                              type="button"
                              onClick={() => {
                                setSyncMenuOpen(false);
                                setPass1('');
                                setPass2('');
                                setRotateRecovery(false);
                                setSyncAuthError('');
                                setSyncAuthMode('change_pass');
                              }}
                              className="flex h-[32px] w-full items-center gap-2.5 rounded-[10px] px-2.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                            >
                              <Pencil className="h-[14px] w-[14px] text-[var(--mote-muted)]" />
                              <span>Change passphrase…</span>
                            </button>
                            <button
                              type="button"
                              onClick={async () => {
                                setSyncMenuOpen(false);
                                setSyncBusy(true);
                                try {
                                  const resp = await api.syncLock();
                                  setSyncStatus(resp.status);
                                  resetSyncAuth();
                                  pushToast({ kind: 'info', message: 'Sync locked' });
                                } catch (err) {
                                  pushToast({ kind: 'error', message: friendlySyncError(err instanceof Error ? err.message : String(err)) });
                                } finally {
                                  setSyncBusy(false);
                                }
                              }}
                              className="flex h-[32px] w-full items-center gap-2.5 rounded-[10px] px-2.5 text-left text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                            >
                              <Lock className="h-[14px] w-[14px] text-[var(--mote-muted)]" />
                              <span>Lock sync</span>
                            </button>
                            <div className="my-1 border-t border-[var(--mote-border)]" />
                            <button
                              type="button"
                              onClick={() => {
                                setSyncMenuOpen(false);
                                setConfirmDisconnectSync(true);
                              }}
                              className="flex h-[32px] w-full items-center gap-2.5 rounded-[10px] px-2.5 text-left text-[var(--mote-danger)] hover:bg-red-500/10 cursor-pointer"
                            >
                              <X className="h-[14px] w-[14px]" />
                              <span>Disconnect…</span>
                            </button>
                        </AnimatedOverlay>
                      </div>
                    </>
                  )}
                </div>
              </div>

              {/* Conditional Sync Error Strip */}
              {syncStatus?.enabled && syncStatus.last_error && (
                <div className="flex items-center gap-[8px]">
                  <AlertTriangle className="h-[13px] w-[13px] shrink-0 text-[var(--mote-danger)]" />
                  <span className="min-w-0 flex-1 text-[12px] text-[var(--mote-danger)]">
                    {friendlySyncError(syncStatus.last_error)}
                  </span>
                  <button
                    type="button"
                    disabled={syncBusy}
                    onClick={async () => {
                      setSyncBusy(true);
                      try {
                        const resp = await api.syncNow();
                        setSyncStatus(resp.status);
                        await refreshWorkspace();
                      } catch (err) {
                        pushToast({ kind: 'error', message: friendlySyncError(err instanceof Error ? err.message : String(err)) });
                      } finally {
                        setSyncBusy(false);
                      }
                    }}
                    className={BTN_OUTLINE_XS}
                  >
                    <RotateCw className="h-3 w-3" />
                    <span>Retry</span>
                  </button>
                </div>
              )}

              {/* Conditional Recent Conflict Copies Box */}
              {syncStatus?.enabled && !conflictsDismissed && conflictNotes.length > 0 && (
                <div className="mote-pop-in space-y-[5px] rounded-[14px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[10px] py-[8px]">
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex items-center gap-1.5 text-[11.5px] font-medium text-[var(--mote-fg)]">
                      <History className="h-[12px] w-[12px] text-amber-500" />
                      <span>Recent conflict copies</span>
                    </div>
                    <button
                      type="button"
                      onClick={() => setConflictsDismissed(true)}
                      className="h-[20px] rounded-[6px] px-1.5 text-[11px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                    >
                      Dismiss
                    </button>
                  </div>
                  <div className="flex flex-wrap gap-[6px]">
                    {conflictNotes.slice(0, 6).map((n) => (
                      <button
                        key={n.id}
                        type="button"
                        onClick={() => navigate({ kind: 'note', noteId: n.id })}
                        className="inline-flex h-[24px] max-w-[220px] items-center gap-1.5 rounded-full border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-wash-subtle)] px-[8px] text-[11.5px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                      >
                        <FileText className="h-[11px] w-[11px] shrink-0 text-[var(--mote-muted)]" />
                        <span className="truncate">{n.title}</span>
                      </button>
                    ))}
                  </div>
                </div>
              )}

              {/* Progressive Disclosure Subpanel: Setup New Encrypted Folder */}
              {syncAuthMode === 'setup' && (
                <div className="mote-pop-in space-y-[8px] rounded-[16px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[10px]">
                  <div className="flex flex-wrap items-center gap-[6px]">
                    <Lock className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
                    <span className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Set sync passphrase</span>
                    <span className="truncate font-mono text-[11px] text-[var(--mote-muted)]">
                      {compactHomePath(syncTargetDir)}
                    </span>
                  </div>
                  <div className="grid grid-cols-1 gap-[8px] sm:grid-cols-2">
                    <PasswordField
                      autoFocus
                      value={pass1}
                      onChange={setPass1}
                      placeholder="New passphrase (8+ characters)"
                      onEnter={() => pass2Ref.current?.focus()}
                      invalid={Boolean(syncAuthError)}
                    />
                    <PasswordField
                      inputRef={pass2Ref}
                      value={pass2}
                      onChange={setPass2}
                      placeholder="Confirm passphrase"
                      onEnter={() => void handleSubmitSetup()}
                      invalid={Boolean(syncAuthError)}
                    />
                  </div>
                  {syncAuthError && <div className="text-[12px] text-[var(--mote-danger)]">{syncAuthError}</div>}
                  <div className="flex items-center gap-[8px]">
                    <button
                      type="button"
                      disabled={syncBusy}
                      onClick={() => void handleSubmitSetup()}
                      className={BTN_PRIMARY_SM}
                    >
                      Enable encrypted sync
                    </button>
                    <button type="button" disabled={syncBusy} onClick={resetSyncAuth} className={BTN_GHOST_SM}>
                      Cancel
                    </button>
                  </div>
                </div>
              )}

              {/* Progressive Disclosure Subpanel: Unlock Existing Encrypted Folder (single auto input) */}
              {activeSyncUnlockVisible && (
                <div className="mote-pop-in space-y-[8px] rounded-[16px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[10px]">
                  <div className="flex flex-wrap items-center gap-[6px]">
                    <Lock className="h-[13px] w-[13px] shrink-0 text-amber-500" />
                    <span className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Unlock encrypted sync folder</span>
                    <span className="truncate font-mono text-[11px] text-[var(--mote-muted)]">
                      {compactHomePath(syncTargetDir || syncStatus?.sync_dir)}
                    </span>
                  </div>
                  <div className="flex items-center gap-[8px]">
                    <div className="min-w-0 flex-1">
                      <PasswordField
                        autoFocus={syncIsSwitching}
                        value={pass1}
                        onChange={setPass1}
                        placeholder="Passphrase or recovery key"
                        onEnter={() => void handleSubmitUnlock()}
                        invalid={Boolean(syncAuthError)}
                      />
                    </div>
                    <button
                      type="button"
                      disabled={syncBusy}
                      onClick={() => void handleSubmitUnlock()}
                      className={BTN_PRIMARY_SM}
                    >
                      Unlock
                    </button>
                    {syncIsSwitching && (
                      <button type="button" disabled={syncBusy} onClick={resetSyncAuth} className={BTN_GHOST_SM}>
                        Cancel
                      </button>
                    )}
                  </div>
                  {syncAuthError && <div className="text-[12px] text-[var(--mote-danger)]">{syncAuthError}</div>}
                </div>
              )}

              {/* Progressive Disclosure Subpanel: Change Passphrase */}
              {syncAuthMode === 'change_pass' && (
                <div className="mote-pop-in space-y-[8px] rounded-[16px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[12px] py-[10px]">
                  <div className="flex items-center gap-[6px]">
                    <Pencil className="h-[13px] w-[13px] shrink-0 text-[var(--mote-accent)]" />
                    <span className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Change passphrase</span>
                  </div>
                  <div className="grid grid-cols-1 gap-[8px] sm:grid-cols-2">
                    <PasswordField
                      autoFocus
                      value={pass1}
                      onChange={setPass1}
                      placeholder="New passphrase (8+ characters)"
                      onEnter={() => pass2Ref.current?.focus()}
                      invalid={Boolean(syncAuthError)}
                    />
                    <PasswordField
                      inputRef={pass2Ref}
                      value={pass2}
                      onChange={setPass2}
                      placeholder="Confirm new passphrase"
                      onEnter={() => void handleSubmitChangePass()}
                      invalid={Boolean(syncAuthError)}
                    />
                  </div>
                  {syncAuthError && <div className="text-[12px] text-[var(--mote-danger)]">{syncAuthError}</div>}
                  <div className="flex flex-wrap items-center justify-between gap-[8px]">
                    <span className="text-[11px] text-[var(--mote-muted)]">
                      Other synced devices will ask for the new passphrase next time they unlock.
                    </span>
                    <div className="flex shrink-0 items-center gap-[6px]">
                      <span className="text-[11.5px] text-[var(--mote-muted)]">Rotate recovery key</span>
                      <PillSwitch ariaLabel="Rotate recovery key" checked={rotateRecovery} onChange={setRotateRecovery} />
                    </div>
                  </div>
                  <div className="flex items-center gap-[8px]">
                    <button
                      type="button"
                      disabled={syncBusy}
                      onClick={() => void handleSubmitChangePass()}
                      className={BTN_PRIMARY_SM}
                    >
                      Save
                    </button>
                    <button type="button" disabled={syncBusy} onClick={resetSyncAuth} className={BTN_GHOST_SM}>
                      Cancel
                    </button>
                  </div>
                </div>
              )}

              {/* Persistent One-Time Recovery Key Card (calm accent border, 1:1 sync_auth_ui.go) */}
              {pendingRecoveryKey && (
                <div className="mote-pop-in space-y-[8px] rounded-[16px] border-[0.5px] border-[var(--mote-accent)]/45 bg-[var(--mote-surface-subtle)] px-[12px] py-[10px]">
                  <div className="flex items-center gap-[6px]">
                    <Lock className="h-[13px] w-[13px] text-[var(--mote-accent)]" />
                    <span className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Save your recovery key</span>
                  </div>
                  <div className="text-[11.5px] text-[var(--mote-muted)]">
                    Store this key safely — it unlocks your encrypted sync folder if you ever forget your passphrase.
                  </div>
                  <div className="select-all rounded-[8px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-[10px] py-[8px] font-mono text-[11.5px] font-medium text-[var(--mote-fg)]">
                    {pendingRecoveryKey}
                  </div>
                  <div className="flex flex-wrap items-center gap-[8px]">
                    <button
                      type="button"
                      onClick={async () => {
                        await navigator.clipboard.writeText(pendingRecoveryKey);
                        pushToast({ kind: 'success', message: 'Recovery key copied' });
                      }}
                      className={BTN_OUTLINE_SM}
                    >
                      Copy
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        const saved = await window.moteDesktop?.saveFile({
                          title: 'Save Mote Recovery Key',
                          defaultPath: 'mote-sync-recovery-key.txt',
                          content: `Mote Sync Recovery Key\n\n${pendingRecoveryKey}\n`,
                          filters: [{ name: 'Text File', extensions: ['txt'] }],
                        });
                        if (saved) pushToast({ kind: 'success', message: 'Recovery key saved' });
                      }}
                      className={BTN_OUTLINE_SM}
                    >
                      Save file…
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        try {
                          const resp = await api.ackSyncRecovery();
                          setSyncStatus(resp.status);
                          pushToast({ kind: 'success', message: 'Recovery key acknowledged' });
                        } catch (err) {
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        }
                      }}
                      className={BTN_PRIMARY_SM}
                    >
                      I&apos;ve saved it
                    </button>
                  </div>
                </div>
              )}
            </div>

            {showPeerRelay && relayStatus && (
              <div data-testid="peer-relay-section" className="space-y-[10px] px-[20px] py-[14px]">
                <div className="flex items-center justify-between gap-[16px]">
                  <div className="min-w-0 flex-1 space-y-[4px]">
                    <div className="flex items-center gap-[8px]">
                      <span className="text-[13.5px] font-medium text-[var(--mote-fg)]">Peer relay</span>
                      {relayPill && (
                        <span className="inline-flex h-[20px] items-center gap-[5px] rounded-full border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[8px] text-[11px] font-medium text-[var(--mote-muted)]">
                          <span className={`h-[6px] w-[6px] rounded-full ${relayPill.dot}`} />
                          <span>{relayPill.label}</span>
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-[6px] text-[11.5px] text-[var(--mote-muted)]">
                      <span className="truncate font-mono text-[11.5px]">
                        {relayStatus.endpoint_host || relayStatus.endpoint}
                      </span>
                      {relayInlineDetail && (
                        <>
                          <span className="opacity-50">·</span>
                          <span>{relayInlineDetail}</span>
                        </>
                      )}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-[6px]">
                    <button
                      type="button"
                      disabled={relayBusy}
                      onClick={async () => {
                        setRelayBusy(true);
                        try {
                          await api.syncRelayNow();
                          await Promise.all([refreshWorkspace(), refreshRelayStatus()]);
                          pushToast({ kind: 'success', message: 'Sync completed' });
                        } catch (err) {
                          await refreshRelayStatus();
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        } finally {
                          setRelayBusy(false);
                        }
                      }}
                      className={BTN_OUTLINE_SM}
                    >
                      <RotateCw className={`h-[13px] w-[13px] ${relayBusy ? 'animate-spin' : ''}`} />
                      <span>Sync now</span>
                    </button>
                    <button
                      type="button"
                      disabled={relayBusy}
                      onClick={async () => {
                        setRelayBusy(true);
                        try {
                          await api.disconnectRelay();
                          await Promise.all([refreshRelayStatus(), loadSyncStatus()]);
                          pushToast({ kind: 'info', message: 'Peer relay disconnected' });
                        } catch (err) {
                          pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                        } finally {
                          setRelayBusy(false);
                        }
                      }}
                      className={BTN_GHOST_SM}
                    >
                      Disconnect
                    </button>
                  </div>
                </div>
                {relayStatus.last_error && (
                  <div className="flex items-center gap-[8px]">
                    <AlertTriangle className="h-[13px] w-[13px] shrink-0 text-[var(--mote-danger)]" />
                    <span className="min-w-0 flex-1 text-[12px] text-[var(--mote-danger)]">
                      {relayStatus.last_error}
                    </span>
                  </div>
                )}
              </div>
            )}

            {/* Section 2: Workspaces */}
            <div className="space-y-[10px] px-[20px] py-[14px]">
              <div className="flex items-center justify-between gap-[16px]">
                <div className="space-y-[3px]">
                  <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Workspaces</div>
                  <div className="text-[11.5px] text-[var(--mote-muted)]">
                    Switch between or create separate local Mote workspace folders.
                  </div>
                </div>
                <button
                  type="button"
                  onClick={async () => {
                    const chosen = await window.moteDesktop?.pickFolder('Open or Create Workspace Folder', dataDir);
                    if (chosen) await switchVault(chosen);
                  }}
                  className={BTN_OUTLINE_SM}
                >
                  <FolderOpen className="h-[14px] w-[14px]" />
                  <span>Open Folder…</span>
                </button>
              </div>

              {recentVaults.length > 0 && (
                <div className="space-y-[4px]">
                  {recentVaults.map((v) => {
                    const isCurrent = v.path === dataDir;
                    const isDefault = v.name === '.mote' || v.name === 'vault';
                    return (
                      <div
                        key={v.path}
                        className="flex min-h-[40px] items-center gap-[10px] rounded-[14px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-[10px] py-[6px]"
                      >
                        <FolderOpen
                          className={`h-[14.5px] w-[14.5px] shrink-0 ${
                            isCurrent ? 'text-[var(--mote-accent)]' : 'text-[var(--mote-muted)]'
                          }`}
                        />
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <span className="truncate text-[12.5px] font-medium text-[var(--mote-fg)]">
                              {isDefault ? 'Default Vault' : v.name}
                            </span>
                            {isCurrent && (
                              <span className="rounded-full bg-[var(--mote-accent-soft)] px-[7px] py-[1px] text-[10.5px] font-semibold text-[var(--mote-accent)]">
                                Active
                              </span>
                            )}
                          </div>
                          <div className="truncate font-mono text-[11px] text-[var(--mote-muted)]">
                            {isDefault ? 'Default workspace' : compactHomePath(v.path)}
                          </div>
                        </div>
                        {!isCurrent && (
                          <button
                            type="button"
                            onClick={() => void switchVault(v.path)}
                            className={BTN_OUTLINE_XS}
                          >
                            Switch
                          </button>
                        )}
                        <div className="flex h-[24px] w-[24px] shrink-0 items-center justify-center">
                          {!isCurrent && (
                            <button
                              type="button"
                              title="Remove from Recent Vaults"
                              aria-label={`Remove ${v.name} from recent vaults`}
                              onClick={async () => {
                                try {
                                  const res = await api.removeRecentVault(v.path);
                                  setRecentVaults(res.recent || []);
                                } catch (err) {
                                  pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                                }
                              }}
                              className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[6px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                            >
                              <X className="h-[13px] w-[13px]" />
                            </button>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {/* Section 3: Data & backup (single row, 3 crisp outline buttons — 1:1 settings_view.go:1485-1524) */}
            <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
              <div className="space-y-[3px]">
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Data &amp; backup</div>
                <div className="text-[11.5px] text-[var(--mote-muted)]">
                  Import Markdown files or folders, or export a full .zip backup.
                </div>
              </div>
              <div className="flex shrink-0 flex-wrap items-center gap-[8px]">
                <label className={`${BTN_OUTLINE_SM} ${importingMd ? 'pointer-events-none opacity-50' : ''}`}>
                  {importingMd ? 'Importing…' : 'Import files…'}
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
                <label className={`${BTN_OUTLINE_SM} ${importingMd ? 'pointer-events-none opacity-50' : ''}`}>
                  Import folder…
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
                  className={BTN_OUTLINE_SM}
                >
                  Export .zip…
                </button>
              </div>
            </div>

            {/* Section 4: Hidden Space (single-row left-text / right-controls matching Updates & Demo rows) */}
            <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
              <div className="min-w-0 flex-1 space-y-[3px]">
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Hidden Space</div>
                <div className="text-[11.5px] text-[var(--mote-muted)]">
                  Hides selected items from views and search ({modKey('CmdOrCtrl+Shift+H')}). Not password-locked or encrypted.
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-[12px]">
                <div className="flex items-center gap-[8px]">
                  <span className="text-[12px] text-[var(--mote-muted)]">Show in sidebar</span>
                  <PillSwitch
                    ariaLabel="Show Hidden in sidebar"
                    checked={Boolean(desktopSettings.show_hidden_in_sidebar)}
                    onChange={(v) => void updateDesktopSettings({ show_hidden_in_sidebar: v })}
                  />
                </div>
                <button
                  type="button"
                  onClick={() => navigate({ kind: 'hidden' })}
                  className={BTN_OUTLINE_SM}
                >
                  <EyeOff className="h-[14px] w-[14px]" />
                  <span>Open Hidden</span>
                </button>
              </div>
            </div>

            {/* Section 5: Updates (single compact row — 1:1 update_controller.go:428-680) */}
            <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
              <div className="min-w-0 flex-1 space-y-[4px]">
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Updates</div>
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[12px]">
                  {updateStatus?.state === 'checking' ? (
                    <span className="text-[var(--mote-muted)]">Mote {version} · Checking for updates…</span>
                  ) : updateStatus?.state === 'up_to_date' ? (
                    <span className="text-[var(--mote-muted)]">Mote {version} · Up to date</span>
                  ) : updateStatus?.state === 'available' ? (
                    <>
                      <span className="text-[var(--mote-accent)]">
                        Mote {version} · {updateStatus.latest_version} available
                      </span>
                      {updateStatus.release_url && (
                        <button
                          type="button"
                          onClick={() => void window.moteDesktop?.openExternalUrl(updateStatus.release_url!)}
                          className="inline-flex items-center gap-0.5 text-[11.5px] text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <span>Release notes</span>
                          <ExternalLink className="h-3 w-3" />
                        </button>
                      )}
                    </>
                  ) : updateStatus?.state === 'downloading' ? (
                    <div className="w-full max-w-[240px] space-y-1.5">
                      <span className="text-[var(--mote-accent)]">
                        Downloading {updateStatus.latest_version || 'update'} · {Math.round(updateStatus.percent || 0)}%
                      </span>
                      <div className="h-[4px] w-full overflow-hidden rounded-full bg-[var(--mote-border-strong)]">
                        <div
                          className="h-full rounded-full bg-[var(--mote-accent)] transition-[width] duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-spring)]"
                          style={{ width: `${Math.min(100, Math.max(4, updateStatus.percent || 0))}%` }}
                        />
                      </div>
                    </div>
                  ) : updateStatus?.state === 'ready' ? (
                    <span className="text-emerald-600 dark:text-emerald-400">
                      {updateStatus.relaunch_needed === false
                        ? `${updateStatus.latest_version || 'Update'} downloaded · Open installer to finish`
                        : `${updateStatus.latest_version || 'Update'} installed · Restart to apply`}
                    </span>
                  ) : updateStatus?.state === 'error' && updateStatus.error ? (
                    <span className="text-[var(--mote-danger)]">Mote {version} · {updateStatus.error}</span>
                  ) : (
                    <span className="text-[var(--mote-muted)]">Mote {version}</span>
                  )}
                </div>
              </div>

              <div className="flex shrink-0 items-center gap-[12px]">
                <div className="flex items-center gap-[7px]">
                  <span className="text-[12px] text-[var(--mote-muted)]">Auto-check</span>
                  <PillSwitch
                    ariaLabel="Auto-check for updates"
                    checked={Boolean(desktopSettings.auto_check_updates)}
                    onChange={(v) => void updateDesktopSettings({ auto_check_updates: v })}
                  />
                </div>
                {updateStatus?.state === 'available' ? (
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
                    className={`${BTN_PRIMARY_SM} min-w-[136px]`}
                  >
                    Update to {updateStatus.latest_version}
                  </button>
                ) : updateStatus?.state === 'ready' ? (
                  <button
                    type="button"
                    disabled={restartingUpdate}
                    onClick={async () => {
                      if (restartingUpdate) return;
                      setRestartingUpdate(true);
                      try {
                        const hostRelaunch = window.moteDesktop?.relaunchAfterUpdate;
                        const st = await api.applyUpdate({ managedByHost: Boolean(hostRelaunch) });
                        setUpdateStatus(st);
                        if (hostRelaunch) {
                          const res = await hostRelaunch({
                            targetPath: st.target_path,
                            installerPath: st.installer_path,
                            relaunchNeeded: st.relaunch_needed,
                          });
                          if (res?.canceled) {
                            setRestartingUpdate(false);
                            return;
                          }
                          if (res && !res.ok) {
                            setRestartingUpdate(false);
                            pushToast({ kind: 'error', message: res.error || 'Could not restart Mote' });
                            return;
                          }
                          if (st.relaunch_needed === false) {
                            setRestartingUpdate(false);
                            pushToast({ kind: 'success', message: 'Installer opened' });
                          }
                        } else {
                          setRestartingUpdate(false);
                          pushToast({
                            kind: 'success',
                            message: st.relaunch_needed === false ? 'Installer launched' : 'Update applied — please restart Mote',
                          });
                        }
                      } catch (err) {
                        setRestartingUpdate(false);
                        pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                      }
                    }}
                    className={`${BTN_PRIMARY_SM} min-w-[136px]`}
                  >
                    {updateStatus.relaunch_needed === false
                      ? 'Open installer'
                      : restartingUpdate
                        ? 'Restarting…'
                        : 'Restart Mote'}
                  </button>
                ) : (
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
                        setUpdateStatus({ state: 'error', current_version: version, update_available: false, error: msg });
                        pushToast({ kind: 'error', message: msg });
                      }
                    }}
                    className={`${BTN_OUTLINE_SM} min-w-[136px]`}
                  >
                    {updateStatus?.state === 'checking'
                      ? 'Checking…'
                      : updateStatus?.state === 'downloading'
                        ? 'Updating…'
                        : 'Check for updates'}
                  </button>
                )}
              </div>
            </div>

            {/* Section 6: Demo workspace */}
            <div className="flex flex-wrap items-center justify-between gap-[16px] px-[20px] py-[14px]">
              <div className="space-y-[3px]">
                <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Demo workspace</div>
                <div className="text-[11.5px] text-[var(--mote-muted)]">
                  Add sample notes, a collection, and a canvas without replacing your existing notes.
                </div>
              </div>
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
                className={BTN_OUTLINE_SM}
              >
                Load demo
              </button>
            </div>

            {/* Section 7: Developer tools (collapsible disclosure — 1:1 settings_view.go:841-888) */}
            <div>
              <button
                type="button"
                onClick={() => setDevToolsOpen((v) => !v)}
                className="flex w-full items-center justify-between gap-[16px] px-[20px] py-[14px] text-left transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <div className="space-y-[3px]">
                  <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Developer tools</div>
                  <div className="text-[11.5px] text-[var(--mote-muted)]">
                    Optional command-line tools and external assistant integrations.
                  </div>
                </div>
                <ChevronRight
                  className={`h-[15px] w-[15px] shrink-0 text-[var(--mote-muted)] transition-transform ${
                    devToolsOpen ? 'rotate-90' : ''
                  }`}
                />
              </button>

              <Collapsible open={devToolsOpen}>
                <div className="divide-y divide-[var(--mote-border)] border-t border-[var(--mote-border)]">
                  <div className="space-y-[12px] px-[20px] py-[16px]">
                    <div className="flex items-center gap-2">
                      <Terminal className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
                      <span className="text-[13.5px] font-semibold text-[var(--mote-fg)]">CLI &amp; Agent Skill</span>
                    </div>
                    <DevSnippetBox
                      label="Install CLI"
                      code="curl -fsSL https://raw.githubusercontent.com/Lynrando/Mote/main/scripts/install.sh | sh"
                      onCopied={() => pushToast({ kind: 'success', message: 'Command copied' })}
                    />
                    <DevSnippetBox
                      label="Sync Mote Skills to AI agents"
                      code="mote skill sync --all"
                      onCopied={() => pushToast({ kind: 'success', message: 'Command copied' })}
                    />
                  </div>
                  <div className="space-y-[12px] px-[20px] py-[16px]">
                    <div className="flex items-center gap-2">
                      <Code2 className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
                      <span className="text-[13.5px] font-semibold text-[var(--mote-fg)]">MCP Server</span>
                    </div>
                    <DevSnippetBox
                      label="Stdio config (Claude Desktop, Cursor, Codex)"
                      code={JSON.stringify({ mcpServers: { mote: { command: 'mote', args: ['mcp'] } } }, null, 2)}
                      onCopied={() => pushToast({ kind: 'success', message: 'MCP config copied' })}
                    />
                    <DevSnippetBox
                      label="Local Streamable HTTP endpoint"
                      code={mcpHttpUrl}
                      onCopied={() => pushToast({ kind: 'success', message: 'Endpoint copied' })}
                    />
                  </div>
                </div>
              </Collapsible>
            </div>

            {/* Section 8: Welcome setup footer row (1:1 settings_view.go:893-911) */}
            <div className="flex items-center justify-between gap-[16px] px-[20px] py-[12px]">
              <span className="text-[13px] font-medium text-[var(--mote-muted)]">Welcome setup</span>
              <button
                type="button"
                onClick={() => window.dispatchEvent(new CustomEvent('mote:replay-onboarding'))}
                className={BTN_GHOST_SM}
              >
                Replay welcome setup
              </button>
            </div>
          </div>
        )}

        {/* ================================================================ */}
        {/* TAB 3: SHORTCUTS — All global & in-app shortcuts editable        */}
        {/* ================================================================ */}
        {tab === 'shortcuts' && (
          <div key="shortcuts" className="mote-view-in space-y-[16px]">
            {hasAnyCustomShortcut && (
              <div className="flex items-center justify-between rounded-[16px] border border-[var(--mote-border)] bg-[var(--mote-card)] px-[16px] py-[9px] text-[12px]">
                <span className="text-[var(--mote-muted)]">Custom keyboard shortcuts active</span>
                <button
                  type="button"
                  onClick={async () => {
                    setRecordingShortcutId(null);
                    setHotkeyError(null);
                    await updatePrefs({ shortcuts: {} });
                    if (desktopSettings.quicknote_hotkey !== DEFAULT_QUICKNOTE_HOTKEY) {
                      await updateDesktopSettings({ quicknote_hotkey: DEFAULT_QUICKNOTE_HOTKEY });
                    }
                    pushToast({ kind: 'success', message: 'All shortcuts reset to defaults' });
                  }}
                  className={BTN_GHOST_XS}
                >
                  Reset all to defaults
                </button>
              </div>
            )}
            {shortcutGroups.map((group) => (
              <div key={group.title} className="mote-card overflow-hidden rounded-[22px]">
                <div className="px-[18px] pt-[12px] pb-[6px] text-[12px] font-semibold text-[var(--mote-muted)]">
                  {group.title}
                </div>
                <div className="divide-y divide-[var(--mote-border)]">
                  {group.rows.map((row) => {
                    if (row.rebindable && row.id) {
                      const rowId = row.id;
                      const isRecording = recordingShortcutId === rowId;
                      const tokens = row.chords[0] || [];
                      const rowError = hotkeyError?.id === rowId ? hotkeyError.message : '';
                      const testId = rowId === 'quick_note' ? 'quicknote-hotkey-input' : `shortcut-input-${rowId}`;
                      const clearTestId = rowId === 'quick_note' ? 'quicknote-hotkey-clear' : `shortcut-clear-${rowId}`;
                      return (
                        <div key={rowId} className="space-y-[6px] px-[18px] py-[11px]">
                          <div className="flex items-center justify-between gap-[16px]">
                            <span className="text-[13px] font-medium text-[var(--mote-fg)]">{row.label}</span>

                            <div className="flex shrink-0 items-center gap-[6px]">
                              {row.isCustom && !isRecording && (
                                <button
                                  type="button"
                                  title="Reset to default shortcut"
                                  onClick={() => {
                                    setHotkeyError(null);
                                    void saveShortcutBinding(rowId, DEFAULT_SHORTCUTS[rowId], 'reset');
                                  }}
                                  className={BTN_GHOST_XS}
                                >
                                  Reset
                                </button>
                              )}

                              {/* Unified Click-to-Record Shortcut Field (click to record; right × clear to disable) */}
                              <div
                                ref={(el) => {
                                  hotkeyBoxRefs.current[rowId] = el;
                                }}
                                role="button"
                                tabIndex={0}
                                title={isRecording ? 'Press a shortcut combination' : 'Click to record shortcut'}
                                data-testid={testId}
                                data-recording={isRecording ? 'true' : 'false'}
                                onClick={() => {
                                  setHotkeyError(null);
                                  setRecordingShortcutId(rowId);
                                }}
                                onKeyDown={(e) => {
                                  if (!isRecording && (e.key === 'Enter' || e.key === ' ')) {
                                    e.preventDefault();
                                    setHotkeyError(null);
                                    setRecordingShortcutId(rowId);
                                  }
                                }}
                                className={`mote-shortcut-field relative inline-flex h-[28px] select-none items-center justify-center rounded-[10px] cursor-pointer ${
                                  isRecording
                                    ? 'min-w-[122px]'
                                    : tokens.length > 0
                                      ? ''
                                      : 'min-w-[116px]'
                                }`}
                              >
                                {isRecording ? (
                                  <span className="px-[10px] text-[12px] font-medium text-[var(--mote-accent)]">
                                    Press shortcut…
                                  </span>
                                ) : tokens.length > 0 ? (
                                  <>
                                    <span className="inline-flex items-center gap-[3px] pr-[26px] pl-[6px]">
                                      {tokens.map((tok, i) => (
                                        <KbdCap key={i}>{tok}</KbdCap>
                                      ))}
                                    </span>
                                    <button
                                      type="button"
                                      title="Disable shortcut"
                                      aria-label={`Clear ${row.label} shortcut`}
                                      data-testid={clearTestId}
                                      onClick={(e) => {
                                        e.stopPropagation();
                                        setHotkeyError(null);
                                        if (recordingShortcutId === rowId) setRecordingShortcutId(null);
                                        void saveShortcutBinding(rowId, '', 'disabled');
                                      }}
                                      className="absolute top-1/2 right-[4px] inline-flex h-[18px] w-[18px] -translate-y-1/2 items-center justify-center rounded-full text-[var(--mote-muted)]/78 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                                    >
                                      <X className="h-[11px] w-[11px]" />
                                    </button>
                                  </>
                                ) : (
                                  <span className="px-[10px] text-[12px] text-[var(--mote-placeholder)]">
                                    Click to set…
                                  </span>
                                )}
                              </div>
                            </div>
                          </div>

                          {rowError ? (
                            <div className="flex items-center gap-[6px] text-[12px] text-[var(--mote-danger)]">
                              <AlertTriangle className="h-[12px] w-[12px] shrink-0" />
                              <span>{rowError}</span>
                            </div>
                          ) : isRecording ? (
                            <div className="flex flex-wrap items-center gap-[5px] text-[12px] text-[var(--mote-muted)]">
                              <span>Press a shortcut combination,</span>
                              <KbdCap>⌫</KbdCap>
                              <span>to clear, or</span>
                              <KbdCap>Esc</KbdCap>
                              <span>to cancel</span>
                            </div>
                          ) : null}
                        </div>
                      );
                    }
                    return (
                      <div key={row.label} className="flex items-center justify-between gap-[16px] px-[18px] py-[11px]">
                        <span className="text-[13px] font-normal text-[var(--mote-fg)]">{row.label}</span>
                        <ShortcutKeyGroups chords={row.chords} />
                      </div>
                    );
                  })}
                </div>
              </div>
            ))}
          </div>
        )}

        {/* ================================================================ */}
        {/* TAB 4: TRASH — ONE single unified card + AlertDialog confirm     */}
        {/* ================================================================ */}
        {tab === 'trash' && (
          <div key="trash" className="mote-card mote-view-in overflow-hidden rounded-[22px]">
            {trashTotal === 0 ? (
              <div className="flex flex-col items-center justify-center gap-[4px] px-[18px] py-[32px] text-center">
                <div className="text-[14px] font-medium text-[var(--mote-fg)]">Trash is empty</div>
                <div className="text-[12px] text-[var(--mote-muted)]">
                  Deleted items stay here until you restore or remove them permanently.
                </div>
              </div>
            ) : (
              <>
                <div className="flex items-center justify-between gap-[12px] border-b border-[var(--mote-border)] px-[18px] py-[10px]">
                  <span className="text-[12px] text-[var(--mote-muted)]">
                    {trashTotal} {trashTotal === 1 ? 'item' : 'items'} · Kept until you restore or remove them permanently.
                  </span>
                  <button
                    type="button"
                    onClick={() => setConfirmEmptyTrash(true)}
                    className="inline-flex h-[24px] shrink-0 items-center rounded-[8px] bg-red-500/10 px-[8px] text-[12px] font-medium text-[var(--mote-danger)] transition-colors hover:bg-red-500/18 cursor-pointer"
                  >
                    Empty Trash
                  </button>
                </div>

                <div className="divide-y divide-[var(--mote-border)]">
                  {trashedItems.map((item) => {
                    const Icon =
                      item.kind === 'note'
                        ? FileText
                        : item.kind === 'whiteboard'
                          ? Shapes
                          : item.kind === 'collection'
                            ? Layers
                            : Folder;
                    return (
                      <div key={`${item.kind}:${item.id}`} className="flex items-center justify-between gap-[12px] px-[18px] py-[11px]">
                        <div className="flex min-w-0 items-center gap-[11px]">
                          <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-[var(--mote-surface-subtle)] text-[var(--mote-muted)]">
                            <Icon className="h-[14px] w-[14px]" />
                          </div>
                          <div className="min-w-0">
                            <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{item.label}</div>
                            <div className="text-[11px] text-[var(--mote-muted)]">
                              {item.kindLabel}
                              {item.deletedAt ? ` · Deleted ${formatRelativeTime(item.deletedAt)}` : ''}
                            </div>
                          </div>
                        </div>

                        <div className="flex shrink-0 items-center gap-[6px]">
                          <button
                            type="button"
                            onClick={async () => {
                              try {
                                if (item.kind === 'note') await api.restoreNote(item.id);
                                else if (item.kind === 'folder') await api.restoreFolder(item.id);
                                else if (item.kind === 'collection') await api.restoreCollection(item.id);
                                else await api.restoreWhiteboard(item.id);
                                await refreshWorkspace();
                                pushToast({ kind: 'success', message: `Restored "${item.label}"` });
                              } catch (err) {
                                pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                              }
                            }}
                            className={BTN_GHOST_XS}
                          >
                            Restore
                          </button>
                          <button
                            type="button"
                            onClick={() => setConfirmPermanentItem({ kind: item.kind, id: item.id, label: item.label })}
                            className="inline-flex h-[24px] shrink-0 items-center rounded-[8px] px-[8px] text-[12px] font-medium text-[var(--mote-muted)] transition-colors hover:bg-red-500/10 hover:text-[var(--mote-danger)] cursor-pointer"
                          >
                            Delete permanently
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              </>
            )}
          </div>
        )}
      </div>

      {/* Destructive AlertDialogs (1:1 dialogs.go) */}
      <AlertDialog
        open={confirmDisconnectSync}
        title="Disconnect sync folder?"
        description="Mote will stop syncing with this folder. Your local notes stay safe on this device."
        confirmLabel="Disconnect sync"
        busy={syncBusy}
        onCancel={() => setConfirmDisconnectSync(false)}
        onConfirm={async () => {
          setSyncBusy(true);
          try {
            const resp = await api.putSyncConfig({ enabled: false, sync_dir: '' });
            setSyncStatus(resp.status);
            resetSyncAuth();
            setConfirmDisconnectSync(false);
            pushToast({ kind: 'info', message: 'Sync disconnected' });
          } catch (err) {
            pushToast({ kind: 'error', message: friendlySyncError(err instanceof Error ? err.message : String(err)) });
          } finally {
            setSyncBusy(false);
          }
        }}
      />

      <AlertDialog
        open={confirmEmptyTrash}
        title="Empty Trash?"
        description={`Permanently delete ${trashTotal} ${trashTotal === 1 ? 'item' : 'items'} in Trash? This action cannot be undone.`}
        confirmLabel="Delete permanently"
        busy={trashBusy}
        onCancel={() => setConfirmEmptyTrash(false)}
        onConfirm={async () => {
          setTrashBusy(true);
          try {
            await api.emptyTrash();
            await refreshWorkspace();
            setConfirmEmptyTrash(false);
            pushToast({ kind: 'info', message: 'Trash emptied' });
          } catch (err) {
            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
          } finally {
            setTrashBusy(false);
          }
        }}
      />

      <AlertDialog
        open={Boolean(confirmPermanentItem)}
        title={`Delete ${confirmPermanentItem?.kind || 'item'} permanently?`}
        description={`"${confirmPermanentItem?.label || ''}" will be permanently removed and cannot be recovered.`}
        confirmLabel="Delete permanently"
        busy={trashBusy}
        onCancel={() => setConfirmPermanentItem(null)}
        onConfirm={async () => {
          if (!confirmPermanentItem) return;
          setTrashBusy(true);
          try {
            const { kind, id, label } = confirmPermanentItem;
            if (kind === 'note') await api.deleteNote(id, true);
            else if (kind === 'folder') await api.deleteFolder(id, true);
            else if (kind === 'collection') await api.deleteCollection(id, true);
            else await api.deleteWhiteboard(id, true);
            await refreshWorkspace();
            setConfirmPermanentItem(null);
            pushToast({ kind: 'info', message: `Permanently deleted "${label}"` });
          } catch (err) {
            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
          } finally {
            setTrashBusy(false);
          }
        }}
      />
    </div>
  );
}
