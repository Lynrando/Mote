import React, { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { AlertTriangle, Check, Download, GitMerge, Link2, RotateCw } from 'lucide-react';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { useWorkspace } from '../state/useWorkspace';
import type { PendingRelayPair, RelayPairPreview } from '../types/mote';

function formatEntityCounts(notes: number, folders: number, databases: number, whiteboards: number): string {
  const parts: string[] = [];
  if (notes > 0) parts.push(`${notes} ${notes === 1 ? 'note' : 'notes'}`);
  if (folders > 0) parts.push(`${folders} ${folders === 1 ? 'folder' : 'folders'}`);
  if (databases > 0) parts.push(`${databases} ${databases === 1 ? 'collection' : 'collections'}`);
  if (whiteboards > 0) parts.push(`${whiteboards} ${whiteboards === 1 ? 'canvas' : 'canvases'}`);
  return parts.length > 0 ? parts.join(' · ') : 'empty workspace';
}

function backupBasename(fullPath: string): string {
  const parts = fullPath.split(/[/\\]/).filter(Boolean);
  return parts[parts.length - 1] || fullPath;
}

/**
 * Deep-link triggered pairing modal for connecting to a peer HTTP relay.
 * Mounted ONLY when a validated mote://relay?url=...&code=... deep link arrives.
 */
export function RelayPairModal({
  pair,
  onClose,
}: {
  pair: PendingRelayPair | null;
  onClose: () => void;
}) {
  const { api, refreshWorkspace, refreshRelayStatus, pushToast } = useWorkspace();
  const open = Boolean(pair);
  const { mounted, closing } = useAnimatedPresence(open, 170);

  const lastPairRef = useRef<PendingRelayPair | null>(null);
  if (pair) lastPairRef.current = pair;
  const activePair = pair ?? lastPairRef.current;

  const [loading, setLoading] = useState(false);
  const [preview, setPreview] = useState<RelayPairPreview | null>(null);
  const [loadError, setLoadError] = useState('');
  const [connectError, setConnectError] = useState('');
  const [mode, setMode] = useState<'merge' | 'replace'>('merge');
  const [connecting, setConnecting] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const cancelRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!pair) return;
    let cancelled = false;
    setLoading(true);
    setLoadError('');
    setConnectError('');
    setPreview(null);
    setMode('merge');

    void api
      .prepareRelayPair(pair.endpoint, pair.code)
      .then((res) => {
        if (cancelled) return;
        setPreview(res);
        if (!res.valid) {
          setLoadError('This pairing link is invalid or has expired.');
        }
      })
      .catch((err) => {
        if (cancelled) return;
        setLoadError(err instanceof Error ? err.message : String(err));
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });

    return () => {
      cancelled = true;
    };
  }, [api, attempt, pair]);

  const handleClose = useCallback(() => {
    if (connecting) return;
    onClose();
  }, [connecting, onClose]);

  // Scoped Esc dismissal; never bind bare Enter to destructive mode.
  useEffect(() => {
    if (!open) return;
    cancelRef.current?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        handleClose();
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [handleClose, open]);

  const handleConnect = async () => {
    if (!pair || !preview || !preview.valid || connecting) return;
    const chosenMode: 'merge' | 'replace' | 'replace_clean' = preview.has_local_user_data
      ? mode
      : preview.recommended_mode;

    setConnecting(true);
    setConnectError('');
    try {
      const res = await api.connectRelay({
        endpoint: pair.endpoint,
        code: pair.code,
        mode: chosenMode,
      });
      await Promise.all([refreshWorkspace(), refreshRelayStatus()]);
      const host = res.status.endpoint_host || preview.endpoint_host || pair.endpoint;
      if (res.backup_path) {
        const fileName = backupBasename(res.backup_path);
        pushToast({
          kind: 'success',
          message: `Connected to ${host} · Backup saved to backups/${fileName}`,
        });
      } else {
        pushToast({
          kind: 'success',
          message: `Connected to ${host}`,
        });
      }
      onClose();
    } catch (err) {
      setConnectError(err instanceof Error ? err.message : String(err));
    } finally {
      setConnecting(false);
    }
  };

  if (!mounted || !activePair) return null;

  const hostLabel = preview?.endpoint_host || activePair.endpoint;
  const remoteSummary = preview
    ? formatEntityCounts(
        preview.remote_note_count,
        preview.remote_folder_count,
        preview.remote_database_count,
        preview.remote_whiteboard_count,
      )
    : '';
  const localSummary = preview
    ? formatEntityCounts(
        preview.local.user_note_count,
        preview.local.user_folder_count,
        preview.local.user_database_count,
        preview.local.user_whiteboard_count,
      )
    : '';

  return createPortal(
    <div
      data-mote-child-overlay={!closing ? 'true' : undefined}
      inert={closing || undefined}
      className={`mote-scrim fixed inset-0 z-[85] flex items-center justify-center p-4 ${
        closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={handleClose}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-labelledby="mote-relay-pair-title"
        onClick={(e) => e.stopPropagation()}
        className={`mote-glass-sheet w-full max-w-[440px] rounded-[24px] p-[22px] ${
          closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
      >
        <div className="flex items-start gap-2.5">
          <div className="mt-0.5 flex h-[30px] w-[30px] shrink-0 items-center justify-center rounded-[10px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] text-[var(--mote-fg)]">
            <Link2 className="h-[15px] w-[15px]" />
          </div>
          <div className="min-w-0 flex-1">
            <h2 id="mote-relay-pair-title" className="text-[15.5px] font-semibold leading-[22px] text-[var(--mote-fg)]">
              Connect peer relay
            </h2>
            <p className="mt-0.5 truncate font-mono text-[11.5px] text-[var(--mote-muted)]">
              {hostLabel}
            </p>
          </div>
        </div>

        {loading && (
          <div className="mt-4 flex items-center gap-2 rounded-[14px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-3.5 py-3 text-[12.5px] text-[var(--mote-muted)]">
            <RotateCw className="h-[13.5px] w-[13.5px] animate-spin shrink-0" />
            <span>Inspecting remote peer…</span>
          </div>
        )}

        {!loading && loadError && (
          <div className="mt-4 space-y-3">
            <div className="flex items-start gap-2 rounded-[14px] border-[0.5px] border-[var(--mote-danger)]/35 bg-red-500/8 px-3.5 py-3 text-[12.5px] text-[var(--mote-danger)]">
              <AlertTriangle className="mt-0.5 h-[14px] w-[14px] shrink-0" />
              <span className="min-w-0 flex-1">{loadError}</span>
            </div>
            <div className="flex items-center justify-end gap-2">
              <button
                ref={cancelRef}
                type="button"
                onClick={handleClose}
                className="mote-pressable inline-flex h-[32px] items-center justify-center rounded-full bg-[var(--mote-wash-subtle)] px-4 text-[13px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                Close
              </button>
              <button
                type="button"
                onClick={() => setAttempt((n) => n + 1)}
                className="mote-pressable inline-flex h-[32px] items-center justify-center rounded-full bg-[#171717] px-4 text-[13px] font-medium text-[#fafafa] hover:opacity-90 dark:bg-[#e5e5e5] dark:text-[#171717] cursor-pointer"
              >
                Retry
              </button>
            </div>
          </div>
        )}

        {!loading && !loadError && preview && preview.valid && (
          <div className="mt-4 space-y-3.5">
            <div className="rounded-[14px] border-[0.5px] border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] px-3.5 py-2.5 text-[12px] text-[var(--mote-muted)]">
              <div className="flex items-center justify-between gap-2">
                <span className="font-medium text-[var(--mote-fg)]">
                  {preview.remote_label || 'Remote peer'}
                </span>
                <span className="tabular-nums">{remoteSummary}</span>
              </div>
              {preview.folder_sync_active && (
                <div className="mt-1.5 text-[11.5px] text-[var(--mote-muted)]">
                  Current Sync folder will be disconnected automatically.
                </div>
              )}
            </div>

            {preview.has_local_user_data && (
              <div role="radiogroup" aria-label="Initial sync mode" className="space-y-2">
                <button
                  type="button"
                  role="radio"
                  aria-checked={mode === 'merge'}
                  disabled={connecting}
                  onClick={() => setMode('merge')}
                  className={`flex w-full items-start gap-2.5 rounded-[14px] border px-3.5 py-2.5 text-left transition-colors cursor-pointer ${
                    mode === 'merge'
                      ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)]'
                      : 'border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] hover:border-[var(--mote-border-strong)]'
                  }`}
                >
                  <GitMerge className="mt-0.5 h-[14px] w-[14px] shrink-0 text-[var(--mote-fg)]" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[13px] font-medium text-[var(--mote-fg)]">Merge both</span>
                      {mode === 'merge' && <Check className="h-[13.5px] w-[13.5px] text-[var(--mote-accent)]" />}
                    </div>
                    <p className="mt-0.5 text-[11.5px] leading-[16px] text-[var(--mote-muted)]">
                      Keep local items ({localSummary}) and combine with the remote peer.
                    </p>
                  </div>
                </button>

                <button
                  type="button"
                  role="radio"
                  aria-checked={mode === 'replace'}
                  disabled={connecting}
                  onClick={() => setMode('replace')}
                  className={`flex w-full items-start gap-2.5 rounded-[14px] border px-3.5 py-2.5 text-left transition-colors cursor-pointer ${
                    mode === 'replace'
                      ? 'border-[var(--mote-accent)] bg-[var(--mote-accent-soft)]'
                      : 'border-[var(--mote-border)] bg-[var(--mote-surface-subtle)] hover:border-[var(--mote-border-strong)]'
                  }`}
                >
                  <Download className="mt-0.5 h-[14px] w-[14px] shrink-0 text-[var(--mote-fg)]" />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-[13px] font-medium text-[var(--mote-fg)]">Use remote only</span>
                      {mode === 'replace' && <Check className="h-[13.5px] w-[13.5px] text-[var(--mote-accent)]" />}
                    </div>
                    <p className="mt-0.5 text-[11.5px] leading-[16px] text-[var(--mote-muted)]">
                      Saves an automatic local .zip backup to backups/ first, then replaces local items.
                    </p>
                  </div>
                </button>
              </div>
            )}

            {connectError && (
              <div className="flex items-start gap-2 rounded-[12px] border-[0.5px] border-[var(--mote-danger)]/35 bg-red-500/8 px-3 py-2 text-[12px] text-[var(--mote-danger)]">
                <AlertTriangle className="mt-0.5 h-[13.5px] w-[13.5px] shrink-0" />
                <span className="min-w-0 flex-1">{connectError}</span>
              </div>
            )}

            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                ref={cancelRef}
                type="button"
                disabled={connecting}
                onClick={handleClose}
                className="mote-pressable inline-flex h-[32px] items-center justify-center rounded-full bg-[var(--mote-wash-subtle)] px-4 text-[13px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-50 cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={connecting}
                onClick={() => void handleConnect()}
                className="mote-pressable inline-flex h-[32px] items-center justify-center gap-1.5 rounded-full bg-[#171717] px-4 text-[13px] font-medium text-[#fafafa] hover:opacity-90 disabled:opacity-50 dark:bg-[#e5e5e5] dark:text-[#171717] cursor-pointer"
              >
                {connecting && <RotateCw className="h-[12.5px] w-[12.5px] animate-spin" />}
                <span>{connecting ? 'Connecting…' : 'Connect & sync'}</span>
              </button>
            </div>
          </div>
        )}
      </div>
    </div>,
    document.body,
  );
}
