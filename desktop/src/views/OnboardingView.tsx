import React, { useEffect, useState } from 'react';
import {
  Check,
  Cloud,
  FileText,
  FolderOpen,
  FolderUp,
  Keyboard,
  Layers,
  Shapes,
  Upload,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { PillSwitch } from '../components/PillSwitch';
import { KbdCap } from '../components/ShortcutKeycaps';
import { formatAcceleratorTokens, parseRecordedShortcut } from '../utils/shortcuts';

function MoteLogoMark({ size }: { size: number }) {
  const radius = Math.round(size * 0.25);
  return (
    <div
      style={{ width: size, height: size, borderRadius: radius }}
      className="mx-auto flex items-center justify-center bg-gradient-to-br from-[#2b8cff] via-[#007aff] to-[#0057d9] shadow-[0_8px_22px_rgba(0,122,255,0.28),inset_0_1px_0_rgba(255,255,255,0.4)]"
    >
      <svg
        width={Math.round(size * 0.56)}
        height={Math.round(size * 0.56)}
        viewBox="0 0 28 28"
        fill="none"
        aria-hidden
      >
        <rect x="3" y="4" width="4" height="20" rx="2" fill="white" />
        <rect x="9.5" y="8" width="4" height="16" rx="2" fill="white" fillOpacity="0.88" />
        <rect x="16" y="6" width="4" height="18" rx="2" fill="white" fillOpacity="0.94" />
        <rect x="22.5" y="10" width="4" height="14" rx="2" fill="white" fillOpacity="0.82" />
      </svg>
    </div>
  );
}

function OnboardingThemePreview({ mode }: { mode: 'system' | 'light' | 'dark' }) {
  const renderMini = (dark: boolean) => (
    <div
      className={`absolute inset-0 flex gap-[4px] p-[6px] ${
        dark
          ? 'bg-gradient-to-br from-[#0e1526] via-[#131a2a] to-[#1a1628]'
          : 'bg-gradient-to-br from-[#eef4fc] via-[#f5f7fc] to-[#f8f0fa]'
      }`}
    >
      <div
        className={`flex w-[31%] flex-col gap-[3.5px] rounded-[6px] p-[4px] ${
          dark ? 'bg-white/[0.08]' : 'bg-white/75'
        }`}
      >
        <div className="flex items-center gap-[2px] pb-[1px]">
          <span className="h-[3.5px] w-[3.5px] rounded-full bg-[#ff5f57]" />
          <span className="h-[3.5px] w-[3.5px] rounded-full bg-[#febc2e]" />
          <span className="h-[3.5px] w-[3.5px] rounded-full bg-[#28c840]" />
        </div>
        <div className={`h-[3px] w-full rounded-full ${dark ? 'bg-white/22' : 'bg-black/14'}`} />
        <div className={`h-[3px] w-4/5 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
        <div className={`h-[3px] w-3/4 rounded-full ${dark ? 'bg-white/12' : 'bg-black/8'}`} />
      </div>
      <div
        className={`flex flex-1 flex-col gap-[4px] rounded-[6px] p-[6px] ${
          dark ? 'bg-white/[0.06]' : 'bg-white/88'
        }`}
      >
        <div className={`h-[4px] w-[55%] rounded-full ${dark ? 'bg-white/42' : 'bg-black/30'}`} />
        <div className={`h-[3px] w-[92%] rounded-full ${dark ? 'bg-white/18' : 'bg-black/12'}`} />
        <div className={`h-[3px] w-[80%] rounded-full ${dark ? 'bg-white/16' : 'bg-black/10'}`} />
      </div>
    </div>
  );

  return (
    <div className="relative h-[82px] w-full overflow-hidden rounded-[10px] border border-black/10 dark:border-white/12">
      {mode === 'system' ? (
        <>
          {renderMini(false)}
          <div className="absolute inset-0" style={{ clipPath: 'polygon(100% 0, 100% 100%, 0 100%)' }}>
            {renderMini(true)}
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
        renderMini(mode === 'dark')
      )}
    </div>
  );
}

export function OnboardingView({ onComplete }: { onComplete: () => void }) {
  const {
    api,
    prefs,
    desktopSettings,
    updatePrefs,
    updateDesktopSettings,
    refreshWorkspace,
    pushToast,
  } = useWorkspace();

  const [step, setStep] = useState<1 | 2>(1);
  const [recordingHotkey, setRecordingHotkey] = useState(false);
  const [hotkeyError, setHotkeyError] = useState('');
  const [loadDemo, setLoadDemo] = useState(!prefs.demo_seeded);
  const [syncDir, setSyncDir] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [confirmPassphrase, setConfirmPassphrase] = useState('');
  const [syncRecoveryKey, setSyncRecoveryKey] = useState('');
  const [busy, setBusy] = useState(false);

  // Unified click-to-record hotkey handler (matching Settings → Shortcuts)
  useEffect(() => {
    if (!recordingHotkey) return;
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      const res = parseRecordedShortcut(e);
      if (res.action === 'ignore') return;
      if (res.action === 'cancel') {
        setRecordingHotkey(false);
        setHotkeyError('');
        return;
      }
      if (res.action === 'clear') {
        setRecordingHotkey(false);
        setHotkeyError('');
        void updateDesktopSettings({ quicknote_hotkey: '' });
        return;
      }
      if (res.action === 'error') {
        setHotkeyError(res.error || 'Invalid shortcut');
        return;
      }
      if (res.action === 'commit' && res.accelerator) {
        setRecordingHotkey(false);
        setHotkeyError('');
        void updateDesktopSettings({ quicknote_hotkey: res.accelerator });
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [recordingHotkey, updateDesktopSettings]);

  // Honor Enter key advertised on "Next ↵" and "Get started ↵" buttons (UX Principle 6 & 7)
  useEffect(() => {
    if (recordingHotkey || syncRecoveryKey) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Enter' || e.metaKey || e.ctrlKey || e.altKey || e.shiftKey) return;
      const target = e.target as HTMLElement | null;
      if (target && target.tagName === 'BUTTON') return; // let focused button click natively
      e.preventDefault();
      if (step === 1) {
        setStep(2);
      } else {
        void finishOnboarding();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [recordingHotkey, step, syncRecoveryKey, busy, loadDemo, syncDir, passphrase, confirmPassphrase]);

  const handleImportMarkdownFiles = async (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0) return;
    try {
      const files: Array<{ path: string; content: string }> = [];
      for (const f of Array.from(fileList)) {
        if (!/\.(md|markdown|txt)$/i.test(f.name)) continue;
        const rel = (f as File & { webkitRelativePath?: string }).webkitRelativePath || f.name;
        files.push({ path: rel, content: await f.text() });
      }
      if (files.length === 0) {
        pushToast({ kind: 'info', message: 'No Markdown files found in selection' });
        return;
      }
      const res = await api.importMarkdown(files);
      await refreshWorkspace();
      pushToast({ kind: 'success', message: `Imported ${res.notes_created} note${res.notes_created === 1 ? '' : 's'} (copied safely)` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Import failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const finishOnboarding = async () => {
    if (busy) return;
    setBusy(true);
    try {
      if (syncDir.trim()) {
        if (passphrase && passphrase.length < 8) {
          pushToast({ kind: 'error', message: 'Sync passphrase must be at least 8 characters' });
          setBusy(false);
          return;
        }
        if (passphrase && passphrase !== confirmPassphrase) {
          pushToast({ kind: 'error', message: 'Passphrases do not match' });
          setBusy(false);
          return;
        }
        const resp = await api.putSyncConfig({
          enabled: true,
          sync_dir: syncDir.trim(),
          passphrase: passphrase || undefined,
        });
        if (resp.recovery_key) {
          setSyncRecoveryKey(resp.recovery_key);
          setBusy(false);
          return;
        }
      }
      if (loadDemo) {
        try {
          await api.seedDemo(false);
        } catch (err) {
          pushToast({ kind: 'error', message: `Could not load starter workspace: ${err instanceof Error ? err.message : String(err)}` });
        }
      }
      await updatePrefs({ onboarding_completed: true });
      await refreshWorkspace();
      onComplete();
    } catch (err) {
      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
    } finally {
      setBusy(false);
    }
  };

  return (
    /* 1:1 main: full-screen Tahoe aurora stage (.mote-app-bg), no dimmed workspace behind */
    <div className="mote-app-bg fixed inset-0 z-[90] flex items-center justify-center p-6">
      <div className="mote-glass-sheet mote-sheet-in flex w-[min(604px,94vw)] flex-col overflow-hidden rounded-[26px]">
        {/* Header: animated pill progress bars left + Skip right */}
        <div className="flex items-center justify-between px-6 pt-5 pb-1">
          <div className="flex items-center gap-1.5">
            <span
              className={`h-[4px] rounded-full transition-[width,background-color] duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-spring)] ${
                step === 1 ? 'w-[28px] bg-[var(--mote-accent)]' : 'w-[18px] bg-zinc-500/25'
              }`}
            />
            <span
              className={`h-[4px] rounded-full transition-[width,background-color] duration-[var(--mote-dur-normal)] ease-[var(--mote-ease-spring)] ${
                step === 2 ? 'w-[28px] bg-[var(--mote-accent)]' : 'w-[18px] bg-zinc-500/25'
              }`}
            />
          </div>
          {!syncRecoveryKey && (
            <button
              type="button"
              onClick={() => {
                void updatePrefs({ onboarding_completed: true });
                onComplete();
              }}
              className="rounded-full px-2.5 py-1 text-[12px] font-medium text-[var(--mote-muted)] hover:bg-black/[0.05] hover:text-[var(--mote-fg)] dark:hover:bg-white/[0.08] cursor-pointer"
            >
              Skip
            </button>
          )}
        </div>

        {/* Body */}
        <div className="px-7 pt-3 pb-6">
          {syncRecoveryKey ? (
            <div className="space-y-4 text-xs">
              <div className="text-center">
                <MoteLogoMark size={44} />
                <h2 className="mt-3 text-[20px] font-bold tracking-tight">Save Your Recovery Key</h2>
                <p className="mt-1 text-[12.5px] text-[var(--mote-muted)]">
                  Store this key somewhere safe. It is shown once and unlocks your encrypted sync folder if you forget your passphrase.
                </p>
              </div>
              <div className="select-all rounded-[14px] border border-amber-500/40 bg-amber-500/10 px-4 py-3 text-center font-mono text-sm">
                {syncRecoveryKey}
              </div>
              <div className="flex items-center justify-between pt-2">
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await navigator.clipboard.writeText(syncRecoveryKey);
                      pushToast({ kind: 'success', message: 'Recovery key copied' });
                    } catch {
                      pushToast({ kind: 'error', message: 'Could not copy recovery key to clipboard' });
                    }
                  }}
                  className="mote-glass-pill rounded-full px-4 py-2 text-[12.5px] font-medium cursor-pointer"
                >
                  Copy Key
                </button>
                <button
                  type="button"
                  onClick={async () => {
                    try {
                      await api.ackSyncRecovery();
                    } catch (err) {
                      pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                    }
                    if (loadDemo) {
                      try {
                        await api.seedDemo(false);
                      } catch (err) {
                        pushToast({ kind: 'error', message: `Could not load starter workspace: ${err instanceof Error ? err.message : String(err)}` });
                      }
                    }
                    await updatePrefs({ onboarding_completed: true });
                    await refreshWorkspace();
                    onComplete();
                  }}
                  className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-5 py-2 text-[13px] font-medium cursor-pointer"
                >
                  <Check className="h-4 w-4" /> I&apos;ve Saved It — Get started
                </button>
              </div>
            </div>
          ) : step === 1 ? (
            <div className="space-y-5">
              {/* Centered Mote 60×60 squircle logo + Title */}
              <div className="text-center">
                <MoteLogoMark size={60} />
                <h1 className="mt-3.5 text-[24px] font-bold tracking-[-0.02em] text-[var(--mote-fg)]">Mote</h1>
                <p className="mt-1 text-[13px] text-[var(--mote-muted)]">
                  Your calm, local-first workspace for notes, collections, and canvases.
                </p>
              </div>

              {/* Grouped 14px Sync Folder + Quick Note panel */}
              <div className="divide-y divide-[var(--mote-border)] overflow-hidden rounded-[14px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/65 text-[12.5px]">
                <div className="space-y-2 px-4 py-3">
                  <div className="flex items-center justify-between gap-3">
                    <div className="flex min-w-0 items-center gap-2.5">
                      <Cloud className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
                      <div className="min-w-0">
                        <div className="font-semibold text-[var(--mote-fg)]">Encrypted Sync Folder</div>
                        <div className="truncate text-[11.5px] text-[var(--mote-muted)]">
                          {syncDir ? syncDir : 'Optional iCloud, Dropbox, or Google Drive folder'}
                        </div>
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={async () => {
                        const chosen = await window.moteDesktop?.pickFolder('Choose Sync Folder');
                        if (chosen) setSyncDir(chosen);
                      }}
                      className="mote-glass-pill inline-flex shrink-0 items-center gap-1 rounded-full px-3 py-1 text-[12px] font-medium cursor-pointer"
                    >
                      <FolderOpen className="h-3.5 w-3.5" />
                      {syncDir ? 'Change…' : 'Choose…'}
                    </button>
                  </div>
                  {syncDir.trim() && (
                    <div className="grid grid-cols-2 gap-2 pt-1">
                      <input
                        type="password"
                        value={passphrase}
                        onChange={(e) => setPassphrase(e.target.value)}
                        placeholder="Passphrase (min 8 chars)"
                        className="mote-field px-2.5 py-1.5 text-xs"
                      />
                      <input
                        type="password"
                        value={confirmPassphrase}
                        onChange={(e) => setConfirmPassphrase(e.target.value)}
                        placeholder="Confirm passphrase"
                        className="mote-field px-2.5 py-1.5 text-xs"
                      />
                    </div>
                  )}
                </div>

                <div className="space-y-1.5 px-4 py-3">
                  <div className="flex items-center justify-between gap-3">
                    <div className="flex items-center gap-2.5">
                      <Keyboard className="h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
                      <div>
                        <div className="font-semibold text-[var(--mote-fg)]">Quick Note</div>
                        <div className="text-[11.5px] text-[var(--mote-muted)]">Capture thoughts from anywhere</div>
                      </div>
                    </div>
                    {(() => {
                      const tokens = formatAcceleratorTokens(desktopSettings.quicknote_hotkey);
                      return (
                        <div
                          role="button"
                          tabIndex={0}
                          onClick={() => {
                            setHotkeyError('');
                            setRecordingHotkey(true);
                          }}
                          onKeyDown={(e) => {
                            if (!recordingHotkey && (e.key === 'Enter' || e.key === ' ')) {
                              e.preventDefault();
                              setHotkeyError('');
                              setRecordingHotkey(true);
                            }
                          }}
                          className={`relative inline-flex h-[28px] select-none items-center justify-center rounded-[10px] border-[0.75px] transition-colors cursor-pointer ${
                            recordingHotkey
                              ? 'min-w-[116px] border-[var(--mote-accent)]/70 bg-[var(--mote-accent-soft)]'
                              : tokens.length > 0
                                ? 'border-[rgba(15,23,42,0.10)] bg-[rgba(15,25,45,0.028)] hover:border-[rgba(15,23,42,0.18)] dark:border-white/[0.10] dark:bg-white/[0.045]'
                                : 'min-w-[104px] border-[rgba(15,23,42,0.10)] bg-[rgba(15,25,45,0.028)] hover:border-[rgba(15,23,42,0.18)] dark:border-white/[0.10] dark:bg-white/[0.045]'
                          }`}
                        >
                          {recordingHotkey ? (
                            <span className="px-[10px] text-[11.5px] font-medium text-[var(--mote-accent)]">
                              Press shortcut…
                            </span>
                          ) : tokens.length > 0 ? (
                            <>
                              <span className="inline-flex items-center gap-[3px] pr-[24px] pl-[6px]">
                                {tokens.map((tok, i) => (
                                  <KbdCap key={i}>{tok}</KbdCap>
                                ))}
                              </span>
                              <button
                                type="button"
                                title="Disable shortcut"
                                aria-label="Clear shortcut"
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setHotkeyError('');
                                  void updateDesktopSettings({ quicknote_hotkey: '' });
                                }}
                                className="absolute top-1/2 right-[4px] inline-flex h-[18px] w-[18px] -translate-y-1/2 items-center justify-center rounded-full text-[var(--mote-muted)]/78 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                              >
                                <X className="h-[11px] w-[11px]" />
                              </button>
                            </>
                          ) : (
                            <span className="px-[10px] text-[11.5px] text-[var(--mote-placeholder)]">
                              Click to set…
                            </span>
                          )}
                        </div>
                      );
                    })()}
                  </div>
                  {hotkeyError && (
                    <div className="text-[11.5px] text-[var(--mote-danger)]">{hotkeyError}</div>
                  )}
                </div>
              </div>

              {/* 82px Miniature macOS Window Appearance Previews */}
              <div>
                <div className="mb-2 text-[12px] font-semibold text-[var(--mote-muted)]">Appearance</div>
                <div className="grid grid-cols-3 gap-3">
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
                        className={`flex flex-col gap-1.5 rounded-[14px] border p-1.5 text-left transition-[transform,border-color,background-color,box-shadow] duration-[var(--mote-dur-fast)] ease-[var(--mote-ease-snappy)] active:scale-[0.98] cursor-pointer ${
                          selected
                            ? 'border-[var(--mote-accent)] bg-[var(--mote-accent)]/[0.06] ring-2 ring-[var(--mote-accent)]/20'
                            : 'border-[var(--mote-border)] hover:border-[var(--mote-border-strong)]'
                        }`}
                      >
                        <OnboardingThemePreview mode={mode} />
                        <div className="flex items-center justify-between px-1 pb-0.5">
                          <span className="text-[12px] font-medium text-[var(--mote-fg)]">{label}</span>
                          {selected && (
                            <span className="inline-flex h-3.5 w-3.5 items-center justify-center rounded-full bg-[var(--mote-accent)] text-white">
                              <Check className="h-2.5 w-2.5" strokeWidth={3} />
                            </span>
                          )}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </div>
            </div>
          ) : (
            <div className="space-y-5">
              {/* Centered 44×44 logo + Step 2 heading */}
              <div className="text-center">
                <MoteLogoMark size={44} />
                <h2 className="mt-3 text-[21px] font-bold tracking-[-0.02em] text-[var(--mote-fg)]">
                  Bring your existing notes
                </h2>
                <p className="mt-1 text-[12.5px] text-[var(--mote-muted)]">
                  Copy in Markdown folders safely without touching originals, or start fresh.
                </p>
              </div>

              {/* Grouped 14px Markdown Import + Demo Workspace Switch */}
              <div className="divide-y divide-[var(--mote-border)] overflow-hidden rounded-[14px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/65 text-[12.5px]">
                <div className="space-y-2.5 px-4 py-3.5">
                  <div className="font-semibold text-[var(--mote-fg)]">Import Markdown or Backup</div>
                  <div className="flex flex-wrap gap-2">
                    <label className="mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3 py-1.5 text-[12px] font-medium">
                      <FolderUp className="h-3.5 w-3.5" /> Markdown Folder…
                      <input
                        type="file"
                        multiple
                        webkitdirectory=""
                        className="hidden"
                        onChange={(e) => void handleImportMarkdownFiles(e.target.files)}
                      />
                    </label>
                    <label className="mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3 py-1.5 text-[12px] font-medium">
                      <Upload className="h-3.5 w-3.5" /> Markdown Files…
                      <input
                        type="file"
                        multiple
                        accept=".md,.markdown,.txt"
                        className="hidden"
                        onChange={(e) => void handleImportMarkdownFiles(e.target.files)}
                      />
                    </label>
                    <label className="mote-glass-pill inline-flex cursor-pointer items-center gap-1.5 rounded-full px-3 py-1.5 text-[12px] font-medium">
                      <Upload className="h-3.5 w-3.5" /> Backup (.zip)…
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
                  </div>
                </div>

                <div className="flex items-center justify-between gap-4 px-4 py-3">
                  <div>
                    <div className="font-semibold text-[var(--mote-fg)]">Include starter workspace</div>
                    <div className="text-[11.5px] text-[var(--mote-muted)]">
                      Sample notes, a Collection, and a Canvas to explore
                    </div>
                  </div>
                  <PillSwitch
                    checked={loadDemo}
                    onChange={setLoadDemo}
                    ariaLabel="Include starter workspace"
                  />
                </div>
              </div>

              {/* 3-Column Capability Strip: Notes | Collections | Canvases */}
              <div className="grid grid-cols-3 gap-2.5 text-center">
                <div className="rounded-[14px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/50 px-3 py-3">
                  <div className="mx-auto mb-1.5 flex h-7 w-7 items-center justify-center rounded-[8px] bg-blue-500/12 text-blue-600 dark:text-blue-400">
                    <FileText className="h-3.5 w-3.5" />
                  </div>
                  <div className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Notes</div>
                  <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">Rich prose, links &amp; code</div>
                </div>
                <div className="rounded-[14px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/50 px-3 py-3">
                  <div className="mx-auto mb-1.5 flex h-7 w-7 items-center justify-center rounded-[8px] bg-purple-500/12 text-purple-600 dark:text-purple-400">
                    <Layers className="h-3.5 w-3.5" />
                  </div>
                  <div className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Collections</div>
                  <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">Tables, boards &amp; calendars</div>
                </div>
                <div className="rounded-[14px] border border-[var(--mote-border)] bg-[var(--mote-surface-solid)]/50 px-3 py-3">
                  <div className="mx-auto mb-1.5 flex h-7 w-7 items-center justify-center rounded-[8px] bg-amber-500/12 text-amber-600 dark:text-amber-400">
                    <Shapes className="h-3.5 w-3.5" />
                  </div>
                  <div className="text-[12.5px] font-semibold text-[var(--mote-fg)]">Canvases</div>
                  <div className="mt-0.5 text-[11px] text-[var(--mote-muted)]">Infinite spatial boards</div>
                </div>
              </div>
            </div>
          )}
        </div>

        {/* 0.5px Hairline Footer */}
        {!syncRecoveryKey && (
          <div className="flex items-center justify-between border-t border-[var(--mote-border)] px-6 py-4">
            {step === 2 ? (
              <button
                type="button"
                onClick={() => setStep(1)}
                className="mote-glass-pill rounded-full px-4 py-1.5 text-[12.5px] font-medium text-[var(--mote-fg)] cursor-pointer"
              >
                Back
              </button>
            ) : (
              <span />
            )}

            {step === 1 ? (
              <button
                type="button"
                onClick={() => setStep(2)}
                className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-5 py-1.5 text-[13px] font-medium cursor-pointer"
              >
                <span>Next</span>
                <span className="opacity-75">↵</span>
              </button>
            ) : (
              <button
                type="button"
                disabled={busy}
                onClick={() => void finishOnboarding()}
                className="mote-glass-accent inline-flex items-center gap-1.5 rounded-full px-5 py-1.5 text-[13px] font-medium disabled:opacity-50 cursor-pointer"
              >
                <span>{busy ? 'Setting up…' : 'Get started'}</span>
                {!busy && <span className="opacity-75">↵</span>}
              </button>
            )}
          </div>
        )}
      </div>
    </div>
  );
}
