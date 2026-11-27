import { ArrowUpRight, ChevronDown, ChevronRight, FileText, Link2, PenTool } from 'lucide-react';
import type { RefObject } from 'react';
import type { BacklinkItem, WhiteboardSummary } from '../core';
import { formatRelativeTime, getNoteDisplayTitle } from './ui/utils';

export interface BacklinksSectionProps {
  backlinks: BacklinkItem[];
  referencedWhiteboards?: WhiteboardSummary[];
  expanded: boolean;
  onToggleExpanded: () => void;
  onOpenBacklink: (item: BacklinkItem) => void;
  onOpenWhiteboard?: (whiteboardId: string) => void;
  sectionRef?: RefObject<HTMLElement | null>;
}

/**
 * Quiet.md frameless backlinks & referencing whiteboards section at the bottom of NoteCanvas.
 * Renders ZERO DOM nodes when both backlinks and referencedWhiteboards are empty to keep the paper pure.
 */
export function BacklinksSection({
  backlinks,
  referencedWhiteboards = [],
  expanded,
  onToggleExpanded,
  onOpenBacklink,
  onOpenWhiteboard,
  sectionRef,
}: BacklinksSectionProps) {
  if (backlinks.length === 0 && referencedWhiteboards.length === 0) {
    return null;
  }

  return (
    <section
      ref={sectionRef}
      data-testid="backlinks-section"
      aria-label="反向链接与所在白板"
      className="mt-16 space-y-6 border-t border-[var(--border-faint)] pt-6"
    >
      {/* Referencing standalone whiteboards ("所在白板") */}
      {referencedWhiteboards.length > 0 && (
        <div data-testid="backlinks-whiteboards-section">
          <div className="mb-2.5 inline-flex items-center gap-1.5 text-xs font-medium tracking-[0.01em] text-[var(--text-muted)]">
            <PenTool className="h-3.5 w-3.5 opacity-70" strokeWidth={1.65} aria-hidden="true" />
            <span>所在白板 · {referencedWhiteboards.length}</span>
          </div>
          <div className="flex flex-wrap gap-2">
            {referencedWhiteboards.map((wb) => {
              const title = wb.title.trim() || '未命名白板';
              return (
                <button
                  key={wb.id}
                  type="button"
                  data-testid={`backlink-whiteboard-${wb.id}`}
                  onClick={() => onOpenWhiteboard?.(wb.id)}
                  className="group inline-flex max-w-[260px] items-center gap-2 rounded-[10px] bg-[var(--bg-subtle)]/75 px-3 py-2 text-left text-xs transition-colors hover:bg-[var(--bg-hover)] focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-[var(--accent)] mote-frame"
                >
                  <PenTool
                    className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)] transition-colors group-hover:text-[var(--accent)]"
                    strokeWidth={1.6}
                    aria-hidden="true"
                  />
                  <span className="truncate font-medium text-[var(--text-primary)]">{title}</span>
                  <span className="shrink-0 text-[10.5px] tabular-nums text-[var(--text-muted)]">
                    {wb.element_count} 个元素
                  </span>
                  <ArrowUpRight
                    className="h-3 w-3 shrink-0 text-[var(--text-muted)] opacity-0 transition-opacity group-hover:opacity-100"
                    aria-hidden="true"
                  />
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* Note-to-note backlinks */}
      {backlinks.length > 0 && (
        <div>
          <button
            type="button"
            data-testid="backlinks-toggle-btn"
            aria-expanded={expanded}
            onClick={onToggleExpanded}
            className="-ml-1.5 inline-flex items-center gap-1.5 rounded-[8px] px-1.5 py-1 text-xs font-medium tracking-[0.01em] text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-secondary)]"
          >
            {expanded ? (
              <ChevronDown className="h-3.5 w-3.5 opacity-75" strokeWidth={1.7} aria-hidden="true" />
            ) : (
              <ChevronRight className="h-3.5 w-3.5 opacity-75" strokeWidth={1.7} aria-hidden="true" />
            )}
            <Link2 className="h-3.5 w-3.5 opacity-70" strokeWidth={1.65} aria-hidden="true" />
            <span>反向链接 · {backlinks.length}</span>
          </button>

          {expanded && (
            <div data-testid="backlinks-list" className="mt-2.5 space-y-1">
              {backlinks.map((item) => {
                const displayTitle = getNoteDisplayTitle({
                  title: item.title,
                  excerpt: item.excerpt,
                });
                const folderPath = item.folder_path.trim();
                const heading = item.heading.trim();
                const snippet = (item.context || item.excerpt || '').trim();

                return (
                  <button
                    key={`${item.note_id}:${heading}`}
                    type="button"
                    data-testid={`backlink-item-${item.note_id}`}
                    data-backlink-note-id={item.note_id}
                    data-backlink-heading={heading}
                    onClick={() => onOpenBacklink(item)}
                    className="group block w-full rounded-[10px] px-3 py-2.5 text-left transition-colors hover:bg-[#f7f7f7] focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-[var(--accent)] dark:hover:bg-[#242426]"
                  >
                    <div className="flex items-center justify-between gap-3">
                      <div className="flex min-w-0 flex-1 items-center gap-1.5">
                        <FileText
                          className="h-3.5 w-3.5 shrink-0 text-[var(--text-muted)] transition-colors group-hover:text-[var(--link-color)]"
                          strokeWidth={1.55}
                          aria-hidden="true"
                        />
                        <span className="truncate text-[13.5px] font-medium text-[var(--text-primary)]">
                          {displayTitle}
                        </span>
                        {folderPath && (
                          <span
                            data-testid="backlink-folder-path"
                            className="inline-flex min-w-0 items-center gap-1 truncate text-[11.5px] text-[var(--text-muted)]"
                          >
                            <span aria-hidden="true" className="opacity-50">
                              ·
                            </span>
                            <span className="truncate">{folderPath}</span>
                          </span>
                        )}
                        {heading && (
                          <span
                            data-testid="backlink-heading"
                            className="shrink-0 rounded-[5px] bg-[var(--bg-hover)] px-1.5 py-0.5 text-[11px] font-normal text-[var(--text-muted)]"
                          >
                            #{heading}
                          </span>
                        )}
                      </div>
                      <span className="shrink-0 text-[11.5px] tabular-nums text-[var(--text-muted)]">
                        {formatRelativeTime(item.updated_at)}
                      </span>
                    </div>

                    {snippet && (
                      <p
                        data-testid="backlink-context"
                        className="mt-1 line-clamp-2 break-words pl-5 text-[12.5px] leading-[1.55] text-[var(--text-secondary)]"
                      >
                        {snippet}
                      </p>
                    )}
                  </button>
                );
              })}
            </div>
          )}
        </div>
      )}
    </section>
  );
}
