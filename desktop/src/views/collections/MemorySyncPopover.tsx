import React, { useEffect, useRef, useState } from 'react';
import { ArrowDownToLine, ArrowUpFromLine, Brain, Eye, RefreshCw } from 'lucide-react';
import { useWorkspace } from '../../state/useWorkspace';
import { Checkbox } from '../../components/Checkbox';

const AGENT_SOURCES = [
  { id: 'claude', label: 'Claude Code', hint: '~/.claude/CLAUDE.md & projects/*/memory' },
  { id: 'cursor', label: 'Cursor', hint: '.cursor/rules/*.mdc' },
  { id: 'codex', label: 'Codex CLI', hint: '~/.codex/AGENTS.md' },
  { id: 'agy', label: 'Antigravity', hint: '~/.gemini/antigravity/knowledge' },
] as const;

interface PreviewSummary {
  importText: string;
  exportTargets: Array<{ target: string; path: string; status: string; count: number }>;
}

export function MemorySyncPopover() {
  const { api, refreshWorkspace, pushToast } = useWorkspace();
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState<string[]>(['claude', 'cursor', 'codex', 'agy']);
  const [pinnedOnly, setPinnedOnly] = useState(true);
  const [customPath, setCustomPath] = useState('');
  const [busy, setBusy] = useState<'preview' | 'import' | 'export' | null>(null);
  const [preview, setPreview] = useState<PreviewSummary | null>(null);
  const ref = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey);
    };
  }, [open]);

  const toggleAgent = (id: string, next: boolean) => {
    setPreview(null);
    setSelected((prev) => (next ? Array.from(new Set([...prev, id])) : prev.filter((x) => x !== id)));
  };

  const handlePreview = async () => {
    setBusy('preview');
    try {
      const [imp, exp] = await Promise.all([
        api.importExternalMemories({
          from: customPath.trim() ? undefined : selected,
          custom_path: customPath.trim() || undefined,
          dry_run: true,
        }),
        api.exportMemories({
          targets: customPath.trim() ? undefined : selected,
          file_path: customPath.trim() || undefined,
          pinned_only: pinnedOnly,
          dry_run: true,
        }),
      ]);
      setPreview({
        importText: `Import: ${imp.scanned_files} file(s) → +${imp.imported} new, ~${imp.updated} update, ${imp.skipped} unchanged`,
        exportTargets: exp.results || [],
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Preview failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setBusy(null);
    }
  };

  const handleImport = async () => {
    setBusy('import');
    try {
      const res = await api.importExternalMemories({
        from: customPath.trim() ? undefined : selected,
        custom_path: customPath.trim() || undefined,
      });
      setPreview(null);
      await refreshWorkspace();
      pushToast({
        kind: 'success',
        message: `Memory import: ${res.imported} added, ${res.updated} updated, ${res.skipped} unchanged (${res.scanned_files} file${res.scanned_files === 1 ? '' : 's'})`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Import failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setBusy(null);
    }
  };

  const handleExport = async () => {
    setBusy('export');
    try {
      const res = await api.exportMemories({
        targets: customPath.trim() ? undefined : selected,
        file_path: customPath.trim() || undefined,
        pinned_only: pinnedOnly,
      });
      setPreview(null);
      const updated = res.results.filter((r) => r.status === 'updated').length;
      const upToDate = res.results.filter((r) => r.status === 'up_to_date').length;
      pushToast({
        kind: 'success',
        message: `Memory export: ${updated} file(s) updated, ${upToDate} up to date`,
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Export failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setBusy(null);
    }
  };

  return (
    <div ref={ref} className="relative">
      <button
        type="button"
        data-testid="memory-sync-trigger"
        onClick={() => setOpen((v) => !v)}
        className="mote-glass-toolbar inline-flex h-[30px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <Brain className="h-3.5 w-3.5 text-[var(--mote-accent)]" />
        <span>Sync Agents</span>
      </button>

      {open && (
        <div
          data-testid="memory-sync-popover"
          className="absolute right-0 top-full z-50 mt-2 w-[348px] rounded-[18px] border border-[var(--mote-border)] bg-white/95 p-4 shadow-[0_18px_48px_rgba(0,0,0,0.16)] backdrop-blur-2xl dark:bg-[#1b202d]/95"
        >
          <div className="mb-2.5 flex items-center justify-between">
            <span className="text-[13px] font-semibold text-[var(--mote-fg)]">External Agent Memory</span>
            <span className="text-[11px] text-[var(--mote-muted)]">Fenced &amp; deduped</span>
          </div>

          <div className="mb-3 space-y-1.5">
            {AGENT_SOURCES.map((ag) => {
              const checked = selected.includes(ag.id);
              return (
                <label
                  key={ag.id}
                  className="flex cursor-pointer items-center gap-2.5 rounded-[10px] border border-[var(--mote-border)]/70 bg-[var(--mote-surface)] px-2.5 py-2 select-none"
                >
                  <Checkbox
                    checked={checked}
                    onChange={(e) => toggleAgent(ag.id, e.target.checked)}
                    aria-label={ag.label}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="text-[12px] font-medium text-[var(--mote-fg)]">{ag.label}</div>
                    <div className="truncate font-mono text-[10px] text-[var(--mote-muted)]">{ag.hint}</div>
                  </div>
                </label>
              );
            })}
          </div>

          <div className="mb-3 space-y-2 border-t border-[var(--mote-border)] pt-2.5">
            <input
              value={customPath}
              onChange={(e) => {
                setPreview(null);
                setCustomPath(e.target.value);
              }}
              placeholder="Optional custom .md / rules path…"
              className="w-full rounded-[9px] border border-[var(--mote-border)] bg-[var(--mote-surface)] px-2.5 py-1.5 text-[12px] text-[var(--mote-fg)] placeholder:text-[var(--mote-muted)]/70 outline-none focus:border-[var(--mote-accent)]"
            />
            <div className="flex items-center justify-between gap-2">
              <label className="flex cursor-pointer items-center gap-2 text-[12px] text-[var(--mote-fg)] select-none">
                <Checkbox
                  checked={pinnedOnly}
                  onChange={(e) => {
                    setPreview(null);
                    setPinnedOnly(e.target.checked);
                  }}
                  aria-label="Export pinned memories only"
                />
                <span>Pinned only</span>
              </label>
              <button
                type="button"
                data-testid="memory-preview-btn"
                disabled={busy !== null}
                onClick={() => void handlePreview()}
                className="inline-flex items-center gap-1 rounded-[8px] bg-[var(--mote-wash-hover)] px-2 py-1 text-[11px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] disabled:opacity-50 cursor-pointer"
              >
                {busy === 'preview' ? <RefreshCw className="h-3 w-3 animate-spin" /> : <Eye className="h-3 w-3" />}
                <span>Preview</span>
              </button>
            </div>
          </div>

          {preview && (
            <div
              data-testid="memory-preview-box"
              className="mb-3 space-y-1.5 rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-surface)] p-2.5 text-[11px]"
            >
              <div className="font-medium text-[var(--mote-fg)]">{preview.importText}</div>
              {preview.exportTargets.length > 0 && (
                <div className="space-y-0.5 border-t border-[var(--mote-border)]/70 pt-1.5 text-[var(--mote-muted)]">
                  {preview.exportTargets.map((r) => (
                    <div key={`${r.target}-${r.path}`} className="flex items-center justify-between gap-2">
                      <span className="truncate font-mono text-[10px]">{r.path}</span>
                      <span className="shrink-0 rounded-full bg-[var(--mote-wash-hover)] px-1.5 py-[1px] text-[10px] text-[var(--mote-fg)]">
                        {r.status} ({r.count})
                      </span>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          <div className="grid grid-cols-2 gap-2">
            <button
              type="button"
              data-testid="memory-import-btn"
              disabled={busy !== null}
              onClick={() => void handleImport()}
              className="inline-flex items-center justify-center gap-1.5 rounded-[10px] border border-[var(--mote-border)] bg-[var(--mote-surface)] py-1.5 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] disabled:opacity-50 cursor-pointer"
            >
              {busy === 'import' ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <ArrowDownToLine className="h-3.5 w-3.5" />}
              <span>Import</span>
            </button>
            <button
              type="button"
              data-testid="memory-export-btn"
              disabled={busy !== null}
              onClick={() => void handleExport()}
              className="inline-flex items-center justify-center gap-1.5 rounded-[10px] bg-[var(--mote-accent)] py-1.5 text-[12px] font-medium text-white hover:opacity-92 disabled:opacity-50 cursor-pointer"
            >
              {busy === 'export' ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <ArrowUpFromLine className="h-3.5 w-3.5" />}
              <span>Export</span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
