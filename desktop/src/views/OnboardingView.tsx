import React, { useEffect, useState } from 'react';
import { ArrowLeft, ArrowRight, Check, Cloud, FolderOpen, Keyboard, Lock, Upload } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';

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
  const [loadDemo, setLoadDemo] = useState(!prefs.demo_seeded);
  const [syncDir, setSyncDir] = useState('');
  const [passphrase, setPassphrase] = useState('');
  const [confirmPassphrase, setConfirmPassphrase] = useState('');
  const [syncRecoveryKey, setSyncRecoveryKey] = useState('');
  const [busy, setBusy] = useState(false);

  // Hotkey recorder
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
      if (parts.length === 0) return;
      const key = e.key === ' ' ? 'Space' : e.key.length === 1 ? e.key.toUpperCase() : e.key;
      parts.push(key);
      setRecordingHotkey(false);
      void updateDesktopSettings({ quicknote_hotkey: parts.join('+') });
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [recordingHotkey, updateDesktopSettings]);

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
        await api.seedDemo(false).catch(() => {});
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
    <div className="fixed inset-0 z-[90] flex items-center justify-center bg-black/50 p-6 backdrop-blur-sm">
      <div className="mote-glass w-full max-w-xl rounded-3xl p-7 shadow-2xl">
        {/* Progress Dots */}
        <div className="mb-6 flex items-center justify-between text-xs text-[var(--mote-muted)]">
          <span className="font-semibold text-[var(--mote-fg)]">Welcome to Mote</span>
          <div className="flex items-center gap-1.5">
            <span className={`h-2 w-6 rounded-full ${step === 1 ? 'bg-[var(--mote-accent)]' : 'bg-[var(--mote-border-strong)]'}`} />
            <span className={`h-2 w-6 rounded-full ${step === 2 ? 'bg-[var(--mote-accent)]' : 'bg-[var(--mote-border-strong)]'}`} />
          </div>
        </div>

        {syncRecoveryKey ? (
          <div className="space-y-4 text-xs">
            <h2 className="text-lg font-bold">Save Your Recovery Key</h2>
            <p className="text-[var(--mote-muted)]">
              Store this key somewhere safe. It is shown once and unlocks your encrypted sync folder if you forget your passphrase.
            </p>
            <div className="select-all rounded-xl border border-amber-500/40 bg-amber-500/10 px-4 py-3 font-mono text-sm">
              {syncRecoveryKey}
            </div>
            <div className="flex items-center justify-between pt-2">
              <button
                type="button"
                onClick={async () => {
                  await navigator.clipboard.writeText(syncRecoveryKey);
                  pushToast({ kind: 'success', message: 'Recovery key copied' });
                }}
                className="rounded-xl border border-[var(--mote-border)] px-3.5 py-2 cursor-pointer"
              >
                Copy Key
              </button>
              <button
                type="button"
                onClick={async () => {
                  await api.ackSyncRecovery().catch(() => {});
                  if (loadDemo) await api.seedDemo(false).catch(() => {});
                  await updatePrefs({ onboarding_completed: true });
                  await refreshWorkspace();
                  onComplete();
                }}
                className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--mote-accent)] px-4 py-2 font-medium text-white cursor-pointer"
              >
                <Check className="h-4 w-4" /> I&apos;ve Saved It — Enter Mote
              </button>
            </div>
          </div>
        ) : step === 1 ? (
          <div className="space-y-6">
            <div>
              <h1 className="text-2xl font-bold tracking-tight">Make Mote feel like home</h1>
              <p className="mt-1 text-xs text-[var(--mote-muted)]">
                Your local-first workspace for notes, collections, and infinite canvases.
              </p>
            </div>

            {/* Visual Theme Cards (UX Principle 1) */}
            <div>
              <div className="mb-2 text-xs font-semibold">Appearance</div>
              <div className="grid grid-cols-3 gap-3">
                {(
                  [
                    ['system', 'System', 'bg-gradient-to-br from-white via-zinc-200 to-slate-900'],
                    ['light', 'Light', 'bg-gradient-to-br from-white to-slate-100'],
                    ['dark', 'Dark', 'bg-gradient-to-br from-slate-900 to-zinc-950'],
                  ] as const
                ).map(([mode, label, cls]) => (
                  <button
                    key={mode}
                    type="button"
                    onClick={() => void updatePrefs({ theme_mode: mode })}
                    className={`rounded-2xl border p-2.5 text-left transition-all cursor-pointer ${
                      prefs.theme_mode === mode
                        ? 'border-[var(--mote-accent)] ring-2 ring-[var(--mote-accent)]/25'
                        : 'border-[var(--mote-border)] hover:border-[var(--mote-border-strong)]'
                    }`}
                  >
                    <div className={`h-14 w-full rounded-xl border border-black/10 ${cls}`} />
                    <div className="mt-2 text-xs font-medium">{label}</div>
                  </button>
                ))}
              </div>
            </div>

            {/* Quick Note Global Hotkey */}
            <div className="flex items-center justify-between rounded-2xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-4 py-3 text-xs">
              <div className="flex items-center gap-2.5">
                <Keyboard className="h-4 w-4 text-[var(--mote-accent)]" />
                <div>
                  <div className="font-semibold">Quick Note Shortcut</div>
                  <div className="text-[var(--mote-muted)]">Capture thoughts from anywhere</div>
                </div>
              </div>
              <button
                type="button"
                onClick={() => setRecordingHotkey(true)}
                className={`rounded-xl border px-3 py-1.5 font-mono font-medium cursor-pointer ${
                  recordingHotkey
                    ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                    : 'border-[var(--mote-border-strong)] bg-[var(--mote-surface-solid)]'
                }`}
              >
                {recordingHotkey ? 'Press keys…' : desktopSettings.quicknote_hotkey || 'Alt+Space'}
              </button>
            </div>

            {/* Demo Workspace Toggle */}
            <label className="flex items-center justify-between rounded-2xl border border-[var(--mote-border)] bg-[var(--mote-card)] px-4 py-3 text-xs cursor-pointer">
              <div>
                <div className="font-semibold">Include starter workspace</div>
                <div className="text-[var(--mote-muted)]">Add example notes, a Collection, and a Canvas to explore</div>
              </div>
              <input
                type="checkbox"
                checked={loadDemo}
                onChange={(e) => setLoadDemo(e.target.checked)}
                className="h-4 w-4 accent-[var(--mote-accent)]"
              />
            </label>

            <div className="flex items-center justify-between pt-2">
              <button
                type="button"
                onClick={() => {
                  void updatePrefs({ onboarding_completed: true });
                  onComplete();
                }}
                className="text-xs text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
              >
                Skip setup
              </button>
              <button
                type="button"
                onClick={() => setStep(2)}
                className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--mote-accent)] px-4 py-2 text-xs font-medium text-white cursor-pointer"
              >
                Continue <ArrowRight className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        ) : (
          <div className="space-y-5 text-xs">
            <div>
              <h2 className="text-xl font-bold tracking-tight">Sync &amp; Import (Optional)</h2>
              <p className="mt-1 text-[var(--mote-muted)]">
                Everything stays private on your device. Connect an encrypted cloud folder or bring existing Markdown notes.
              </p>
            </div>

            {/* Optional Encrypted Sync */}
            <div className="space-y-2.5 rounded-2xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-4">
              <div className="flex items-center gap-2 font-semibold">
                <Cloud className="h-4 w-4 text-[var(--mote-accent)]" />
                <span>Encrypted Cloud Folder Sync</span>
              </div>
              <div className="flex gap-2">
                <input
                  value={syncDir}
                  onChange={(e) => setSyncDir(e.target.value)}
                  placeholder="Optional iCloud / Dropbox / Google Drive folder…"
                  className="min-w-0 flex-1 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-1.5 font-mono text-[11px] outline-none"
                />
                <button
                  type="button"
                  onClick={async () => {
                    const chosen = await window.moteDesktop?.pickFolder('Choose Sync Folder');
                    if (chosen) setSyncDir(chosen);
                  }}
                  className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] px-3 py-1.5 cursor-pointer"
                >
                  <FolderOpen className="h-3.5 w-3.5" /> Browse…
                </button>
              </div>
              {syncDir.trim() && (
                <div className="grid grid-cols-2 gap-2 pt-1">
                  <input
                    type="password"
                    value={passphrase}
                    onChange={(e) => setPassphrase(e.target.value)}
                    placeholder="Passphrase (min 8 chars)"
                    className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-1.5 outline-none"
                  />
                  <input
                    type="password"
                    value={confirmPassphrase}
                    onChange={(e) => setConfirmPassphrase(e.target.value)}
                    placeholder="Confirm passphrase"
                    className="rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-1.5 outline-none"
                  />
                </div>
              )}
              <div className="flex items-center gap-1.5 text-[11px] text-[var(--mote-muted)]">
                <Lock className="h-3 w-3" /> End-to-end encrypted locally before any cloud provider sees your notes.
              </div>
            </div>

            {/* Copy-only Markdown / Zip Import */}
            <div className="space-y-2.5 rounded-2xl border border-[var(--mote-border)] bg-[var(--mote-card)] p-4">
              <div className="font-semibold">Import Existing Notes (Copy-Only)</div>
              <div className="flex flex-wrap gap-2">
                <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-1.5 hover:border-[var(--mote-accent)]">
                  <Upload className="h-3.5 w-3.5" /> Import Markdown Files…
                  <input
                    type="file"
                    multiple
                    accept=".md,.markdown,.txt"
                    className="hidden"
                    onChange={(e) => void handleImportMarkdownFiles(e.target.files)}
                  />
                </label>
                <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-xl border border-[var(--mote-border)] bg-[var(--mote-surface-solid)] px-3 py-1.5 hover:border-[var(--mote-accent)]">
                  <Upload className="h-3.5 w-3.5" /> Import Backup (.zip)…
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

            <div className="flex items-center justify-between pt-2">
              <button
                type="button"
                onClick={() => setStep(1)}
                className="inline-flex items-center gap-1 rounded-xl border border-[var(--mote-border)] px-3.5 py-2 cursor-pointer"
              >
                <ArrowLeft className="h-3.5 w-3.5" /> Back
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => void finishOnboarding()}
                className="inline-flex items-center gap-1.5 rounded-xl bg-[var(--mote-accent)] px-4 py-2 font-medium text-white disabled:opacity-50 cursor-pointer"
              >
                <Check className="h-4 w-4" /> {busy ? 'Finishing…' : 'Start Using Mote'}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
