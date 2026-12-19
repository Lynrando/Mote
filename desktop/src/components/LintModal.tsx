import { useCallback, useEffect, useState } from 'react';
import { AlertCircle, AlertTriangle, Check, CheckCircle2, Columns2, Info, RefreshCw, Wrench, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { SegmentedGlassPill } from './SegmentedGlassPill';
import type { LintReport } from '../types/mote';

const SCOPES = ['all', 'links', 'structure', 'hygiene', 'inbox', 'memory'] as const;

const LINT_CATEGORY_LABELS: Record<string, string> = {
  broken_link: 'Broken link',
  broken_asset: 'Missing asset',
  unlinked_mention: 'Unlinked mention',
  orphan_note: 'Orphan note',
  empty_or_untitled: 'Untitled or empty',
  duplicate_title: 'Duplicate title',
  tag_drift: 'Tag drift',
  heading_jump: 'Heading skip',
  open_comment_old: 'Old open comment',
  expiring_inbox: 'Expiring inbox',
  stale_memory: 'Stale memory',
};

function formatLintCategory(cat: string): string {
  const hit = LINT_CATEGORY_LABELS[cat];
  if (hit) return hit;
  const spaced = cat.replace(/_/g, ' ').trim();
  return spaced ? spaced[0].toUpperCase() + spaced.slice(1) : 'Issue';
}

export function LintModal() {
  const { api, lintModalOpen, setLintModalOpen, navigate, refreshWorkspace, pushToast } = useWorkspace();
  const [scope, setScope] = useState<(typeof SCOPES)[number]>('all');
  const [report, setReport] = useState<LintReport | null>(null);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [fixing, setFixing] = useState(false);
  const [fixingId, setFixingId] = useState<string | null>(null);

  const runLint = useCallback(
    async (sc: string) => {
      setLoading(true);
      setLoadError(null);
      try {
        const rep = await api.lintWorkspace(sc);
        setReport(rep);
      } catch (err) {
        const msg = err instanceof Error ? err.message : String(err);
        setLoadError(msg);
        pushToast({ kind: 'error', message: `Lint failed: ${msg}` });
      } finally {
        setLoading(false);
      }
    },
    [api, pushToast],
  );

  useEffect(() => {
    if (lintModalOpen) {
      void runLint(scope);
    }
  }, [lintModalOpen, runLint, scope]);

  useEffect(() => {
    if (!lintModalOpen) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setLintModalOpen(false);
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [lintModalOpen, setLintModalOpen]);

  const { mounted, closing } = useAnimatedPresence(lintModalOpen, 170);

  if (!mounted) return null;

  const handleAutoFix = async () => {
    setFixing(true);
    try {
      const res = await api.applyLintFixes({ scope, dry_run: false });
      await Promise.all([runLint(scope), refreshWorkspace()]);
      pushToast({ kind: 'success', message: `Applied ${res.count} safe workspace fix(es)` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Auto-fix failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setFixing(false);
    }
  };

  const handleFixOne = async (findingId: string) => {
    if (fixingId || fixing) return;
    setFixingId(findingId);
    try {
      const res = await api.applyLintFixes({ scope, ids: [findingId], dry_run: false });
      await Promise.all([runLint(scope), refreshWorkspace()]);
      pushToast({ kind: 'success', message: res.count > 0 ? 'Applied fix' : 'No change needed' });
    } catch (err) {
      pushToast({ kind: 'error', message: `Fix failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setFixingId(null);
    }
  };

  return (
    <div
      inert={closing || undefined}
      className={`mote-scrim fixed inset-0 z-50 flex items-center justify-center p-4 ${
        closing ? 'mote-scrim-out' : 'mote-fade-in'
      }`}
      onClick={() => setLintModalOpen(false)}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Workspace Lint"
        data-testid="lint-modal"
        onClick={(e) => e.stopPropagation()}
        className={`mote-glass-sheet flex max-h-[78vh] w-full max-w-[660px] flex-col overflow-hidden rounded-[26px] ${
          closing ? 'mote-sheet-out' : 'mote-sheet-in'
        }`}
      >
        <div className="flex items-center justify-between border-b border-[var(--mote-border)] px-5 py-3.5">
          <div className="flex items-center gap-2">
            <Wrench className="h-4 w-4 text-[var(--mote-accent)]" />
            <span className="text-[14px] font-semibold text-[var(--mote-fg)]">Workspace Lint</span>
            {report && (
              <span className="text-[11.5px] text-[var(--mote-muted)]">
                {report.scanned_notes} notes · {report.duration_ms}ms
              </span>
            )}
          </div>
          <button
            type="button"
            title="Close (Esc)"
            aria-label="Close workspace lint"
            onClick={() => setLintModalOpen(false)}
            className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Gliding Scope pills & Fix button */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--mote-border)]/70 px-5 py-2.5">
          <SegmentedGlassPill
            ariaLabel="Lint scope"
            value={scope}
            onChange={(next) => setScope(next)}
            surfaceClassName="mote-segment-track"
            heightClass="h-[30px]"
            defaultButtonClass="px-2.5 text-[11.5px] capitalize"
            options={SCOPES.map((sc) => ({ id: sc, label: sc }))}
          />
          <div className="flex items-center gap-1.5">
            {report && report.summary.auto_fixable > 0 && (
              <button
                type="button"
                data-testid="lint-autofix-btn"
                disabled={fixing}
                onClick={() => void handleAutoFix()}
                className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-accent)] px-3 py-1 text-[11.5px] font-medium text-white hover:opacity-92 disabled:opacity-50 cursor-pointer"
              >
                <Wrench className="h-3 w-3" />
                <span>{fixing ? 'Fixing…' : `Fix Safe (${report.summary.auto_fixable})`}</span>
              </button>
            )}
            <button
              type="button"
              title="Re-scan workspace"
              aria-label="Re-scan workspace"
              onClick={() => void runLint(scope)}
              className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${loading ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>

        {/* Findings List */}
        <div className="flex-1 overflow-y-auto px-5 py-3">
          {loading && !report ? (
            <div className="py-12 text-center text-[13px] text-[var(--mote-muted)]">Scanning workspace…</div>
          ) : loadError && !report ? (
            <div className="flex flex-col items-center justify-center gap-2 py-12 text-center">
              <AlertCircle className="h-8 w-8 text-rose-500" />
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">Could not scan workspace</div>
              <div className="max-w-sm text-[12px] text-[var(--mote-muted)]">{loadError}</div>
              <button
                type="button"
                onClick={() => void runLint(scope)}
                className="mt-1 inline-flex items-center gap-1.5 rounded-full bg-[var(--mote-accent)] px-3.5 py-1.5 text-[12px] font-medium text-white hover:opacity-92 cursor-pointer"
              >
                <RefreshCw className="h-3.5 w-3.5" /> Retry
              </button>
            </div>
          ) : !report || report.findings.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <CheckCircle2 className="mb-2 h-8 w-8 text-emerald-500" />
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">Workspace looks clean</div>
              <div className="mt-1 text-[12px] text-[var(--mote-muted)]">
                No lint issues found in scope “{scope}”.
              </div>
            </div>
          ) : (
            <div key={scope} className="mote-view-in space-y-1.5">
              {report.findings.map((f) => (
                <div
                  key={f.id}
                  onClick={(e) => {
                    if (f.note_id) {
                      const inSplit = e.metaKey || e.ctrlKey;
                      navigate({ kind: 'note', noteId: f.note_id }, { split: inSplit });
                      if (!inSplit) setLintModalOpen(false);
                    }
                  }}
                  className={`group flex items-start gap-2.5 rounded-[12px] border border-[var(--mote-border)] bg-[var(--mote-card)] px-3 py-2.5 text-[12.5px] ${
                    f.note_id ? 'cursor-pointer hover:border-[var(--mote-accent)]/50' : ''
                  }`}
                >
                  {f.severity === 'error' ? (
                    <AlertCircle className="mt-0.5 h-4 w-4 shrink-0 text-rose-500" />
                  ) : f.severity === 'warning' ? (
                    <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
                  ) : (
                    <Info className="mt-0.5 h-4 w-4 shrink-0 text-[var(--mote-accent)]" />
                  )}
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="font-medium text-[var(--mote-fg)]">{f.note_title || 'Workspace'}</span>
                      <span className="rounded-full bg-[var(--mote-wash-hover)] px-1.5 py-[1px] text-[10px] text-[var(--mote-muted)]">
                        {formatLintCategory(f.category)}
                      </span>
                    </div>
                    <div className="mt-0.5 text-[12px] text-[var(--mote-muted)]">{f.message}</div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1 self-center">
                    {f.note_id && (
                      <button
                        type="button"
                        title="Open in Split View (keep Lint open)"
                        aria-label="Open note in Split View"
                        onClick={(e) => {
                          e.stopPropagation();
                          navigate({ kind: 'note', noteId: f.note_id! }, { split: true });
                        }}
                        className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-full text-[var(--mote-muted)] opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100 hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                      >
                        <Columns2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                    {f.auto_fixable && (
                      <button
                        type="button"
                        data-testid={`lint-fix-one-${f.id}`}
                        disabled={fixing || fixingId === f.id}
                        onClick={(e) => {
                          e.stopPropagation();
                          void handleFixOne(f.id);
                        }}
                        className="inline-flex h-[24px] items-center gap-1 rounded-full bg-emerald-500/14 px-2.5 text-[11px] font-medium text-emerald-700 hover:bg-emerald-500/22 disabled:opacity-45 dark:text-emerald-300 cursor-pointer"
                      >
                        <Check className="h-3 w-3" />
                        <span>{fixingId === f.id ? 'Fixing…' : 'Fix'}</span>
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
