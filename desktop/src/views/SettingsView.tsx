import { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  ArrowLeft,
  ChevronRight,
  Code2,
  ExternalLink,
  EyeOff,
  FileText,
  Folder,
  FolderOpen,
  History,
  Lock,
  MoreHorizontal,
  Pencil,
  RotateCw,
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
import type { SyncStatus, UpdateStatus } from '../types/mote';
import { formatRelativeTime, modKey } from '../utils/format';
import { compactHomePath, friendlySyncError } from '../utils/shortcuts';
import {
  BTN_GHOST_SM,
  BTN_OUTLINE_SM,
  BTN_OUTLINE_XS,
  BTN_PRIMARY_SM,
  DevSnippetBox,
  PasswordField,
} from './settings/SettingsPrimitives';
import { AppearanceTab } from './settings/AppearanceTab';
import { ShortcutsTab } from './settings/ShortcutsTab';
import { TrashTab, collectTrashedWorkspaceItems } from './settings/TrashTab';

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
    canGoBack,
    goBack,
    pushToast,
  } = useWorkspace();

  const handleBack = () => {
    if (canGoBack) goBack();
    else navigate({ kind: 'home' });
  };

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

  // Child tab Escape-suppression flags
  const [recordingShortcut, setRecordingShortcut] = useState(false);
  const [trashDialogOpen, setTrashDialogOpen] = useState(false);

  // Recent vaults local list (syncs with context + immediate removal feedback)
  const [recentVaults, setRecentVaults] = useState(vaults?.recent || []);
  useEffect(() => {
    setRecentVaults(vaults?.recent || []);
  }, [vaults?.recent]);

  // Developer tools & connected-mode local workspaces disclosure
  const [devToolsOpen, setDevToolsOpen] = useState(false);
  const [localWorkspacesOpen, setLocalWorkspacesOpen] = useState(false);

  const uniqueLocalWorkspaceCount = useMemo(() => {
    const seen = new Set<string>();
    if (dataDir) seen.add(dataDir);
    for (const v of recentVaults) {
      if (v.path) seen.add(v.path);
    }
    return seen.size;
  }, [dataDir, recentVaults]);

  // Markdown import busy state
  const [importingMd, setImportingMd] = useState(false);

  // Software updater state
  const [updateStatus, setUpdateStatus] = useState<UpdateStatus | null>(null);
  const [restartingUpdate, setRestartingUpdate] = useState(false);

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

  // Click-outside for Sync ⋯ menu
  useEffect(() => {
    if (!syncMenuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (syncMenuRef.current && !syncMenuRef.current.contains(e.target as Node)) {
        setSyncMenuOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [syncMenuOpen]);

  // Layered Esc dismissal (1:1 settings_view.go:90-123)
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      if (confirmDisconnectSync || trashDialogOpen || recordingShortcut) return;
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
      if (canGoBack) goBack();
      else navigate({ kind: 'home' });
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [canGoBack, confirmDisconnectSync, goBack, navigate, recordingShortcut, syncAuthMode, syncMenuOpen, trashDialogOpen]);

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

  const trashedItems = useMemo(() => collectTrashedWorkspaceItems(workspace), [workspace]);
  const trashTotal = trashedItems.length;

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
            onClick={handleBack}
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
        {tab === 'appearance' && <AppearanceTab prefs={prefs} updatePrefs={updatePrefs} />}

        {/* ================================================================ */}
        {/* TAB 2: SYNC & DATA — ONE single unified card, 8 sections (1:1)   */}
        {/* ================================================================ */}
        {tab === 'sync-data' && (
          <div key="sync-data" className="mote-card mote-view-in divide-y divide-[var(--mote-border)] overflow-hidden rounded-[22px]">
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

            {/* Section 1: Sync folder (hidden when peer relay is connected unless folder sync is already enabled) */}
            {(!showPeerRelay || Boolean(syncStatus?.enabled)) && (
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
                          className="mote-glass-popover absolute right-0 top-full z-50 mt-1.5 w-[224px] rounded-[14px] p-[4px] text-[13px]"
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
            )}

            {/* Section 2: Workspaces (hidden on single-vault peer relay; collapsed disclosure when multiple local vaults exist) */}
            {(!showPeerRelay || uniqueLocalWorkspaceCount > 1) && (() => {
              const vaultRows = recentVaults.length > 0 && (
                <div className="space-y-[4px]">
                  {recentVaults.map((v) => {
                    const isCurrent = v.path === dataDir;
                    const isDefault = v.name === '.mote' || v.name === 'vault';
                    return (
                      <div
                        key={v.path}
                        className="mote-glass-well flex min-h-[42px] items-center gap-[10px] rounded-[12px] px-[12px] py-[7px]"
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
              );

              const openFolderBtn = (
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
              );

              if (showPeerRelay) {
                return (
                  <div data-testid="local-workspaces-disclosure">
                    <button
                      type="button"
                      onClick={() => setLocalWorkspacesOpen((v) => !v)}
                      className="flex w-full items-center justify-between gap-[16px] px-[20px] py-[14px] text-left transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                    >
                      <div className="flex items-center gap-[8px]">
                        <span className="text-[13.5px] font-medium text-[var(--mote-fg)]">Local workspaces</span>
                        <span className="rounded-full bg-[var(--mote-surface-subtle)] px-[7px] py-[1px] text-[11px] font-medium tabular-nums text-[var(--mote-muted)]">
                          {uniqueLocalWorkspaceCount}
                        </span>
                      </div>
                      <ChevronRight
                        className={`h-[15px] w-[15px] shrink-0 text-[var(--mote-muted)] transition-transform ${
                          localWorkspacesOpen ? 'rotate-90' : ''
                        }`}
                      />
                    </button>
                    <Collapsible open={localWorkspacesOpen}>
                      {() => (
                        <div className="space-y-[10px] px-[20px] pb-[14px]">
                          <div className="flex items-center justify-between gap-[16px]">
                            <div className="text-[11.5px] text-[var(--mote-muted)]">
                              Switch between or create separate local Mote workspace folders.
                            </div>
                            {openFolderBtn}
                          </div>
                          {vaultRows}
                        </div>
                      )}
                    </Collapsible>
                  </div>
                );
              }

              return (
                <div data-testid="local-workspaces-section" className="space-y-[10px] px-[20px] py-[14px]">
                  <div className="flex items-center justify-between gap-[16px]">
                    <div className="space-y-[3px]">
                      <div className="text-[13.5px] font-medium text-[var(--mote-fg)]">Workspaces</div>
                      <div className="text-[11.5px] text-[var(--mote-muted)]">
                        Switch between or create separate local Mote workspace folders.
                      </div>
                    </div>
                    {openFolderBtn}
                  </div>
                  {vaultRows}
                </div>
              );
            })()}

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
          <ShortcutsTab
            prefs={prefs}
            desktopSettings={desktopSettings}
            updatePrefs={updatePrefs}
            updateDesktopSettings={updateDesktopSettings}
            pushToast={pushToast}
            onRecordingChange={setRecordingShortcut}
          />
        )}

        {/* ================================================================ */}
        {/* TAB 4: TRASH — ONE single unified card + AlertDialog confirm     */}
        {/* ================================================================ */}
        {tab === 'trash' && (
          <TrashTab
            api={api}
            trashedItems={trashedItems}
            refreshWorkspace={refreshWorkspace}
            pushToast={pushToast}
            onDialogOpenChange={setTrashDialogOpen}
          />
        )}
      </div>

      {/* Destructive AlertDialog (1:1 dialogs.go) */}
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
    </div>
  );
}
