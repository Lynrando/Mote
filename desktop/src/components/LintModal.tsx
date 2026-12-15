import React, { useCallback, useEffect, useState } from 'react';
import { AlertCircle, AlertTriangle, CheckCircle2, Info, RefreshCw, Wrench, X } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import type { LintReport } from '../types/mote';

const SCOPES = ['all', 'links', 'structure', 'hygiene', 'inbox', 'memory'] as const;

export function LintModal() {
  const { api, lintModalOpen, setLintModalOpen, navigate, refreshWorkspace, pushToast } = useWorkspace();
  const [scope, setScope] = useState<(typeof SCOPES)[number]>('all');
  const [report, setReport] = useState<LintReport | null>(null);
  const [loading, setLoading] = useState(false);
  const [fixing, setFixing] = useState(false);

  const runLint = useCallback(
    async (sc: string) => {
      setLoading(true);
      try {
        const rep = await api.lintWorkspace(sc);
        setReport(rep);
      } catch (err) {
        pushToast({ kind: 'error', message: `Lint failed: ${err instanceof Error ? err.message : String(err)}` });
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
      if (e.key === 'Escape') setLintModalOpen(false);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [lintModalOpen, setLintModalOpen]);

  if (!lintModalOpen) return null;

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

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[2px]"
      onClick={() => setLintModalOpen(false)}
    >
      <div
        data-testid="lint-modal"
        onClick={(e) => e.stopPropagation()}
        className="flex max-h-[78vh] w-full max-w-[660px] flex-col overflow-hidden rounded-[22px] border border-[var(--mote-border)] bg-white/96 shadow-2xl backdrop-blur-2xl dark:bg-[#1b202d]/96"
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
            onClick={() => setLintModalOpen(false)}
            className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Scope pills & Fix button */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--mote-border)]/70 px-5 py-2.5">
          <div className="flex flex-wrap items-center gap-1">
            {SCOPES.map((sc) => (
              <button
                key={sc}
                type="button"
                onClick={() => setScope(sc)}
                className={`rounded-full px-2.5 py-1 text-[11.5px] font-medium capitalize transition-colors cursor-pointer ${
                  scope === sc
                    ? 'bg-[var(--mote-accent)] text-white'
                    : 'bg-[var(--mote-wash-hover)] text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
                }`}
              >
                {sc}
              </button>
            ))}
          </div>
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
          ) : !report || report.findings.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-12 text-center">
              <CheckCircle2 className="mb-2 h-8 w-8 text-emerald-500" />
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">Workspace looks clean</div>
              <div className="mt-1 text-[12px] text-[var(--mote-muted)]">
                No lint issues found in scope “{scope}”.
              </div>
            </div>
          ) : (
            <div className="space-y-1.5">
              {report.findings.map((f) => (
                <div
                  key={f.id}
                  onClick={() => {
                    if (f.note_id) {
                      navigate({ kind: 'note', noteId: f.note_id });
                      setLintModalOpen(false);
                    }
                  }}
                  className={`flex items-start gap-2.5 rounded-[12px] border border-[var(--mote-border)] bg-[var(--mote-card)] px-3 py-2.5 text-[12.5px] ${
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
                        {f.category}
                      </span>
                      {f.auto_fixable && (
                        <span className="rounded-full bg-emerald-500/12 px-1.5 py-[1px] text-[10px] font-medium text-emerald-600 dark:text-emerald-400">
                          auto-fixable
                        </span>
                      )}
                    </div>
                    <div className="mt-0.5 text-[12px] text-[var(--mote-muted)]">{f.message}</div>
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
