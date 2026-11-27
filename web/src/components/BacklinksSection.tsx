import { ChevronDown, ChevronRight, FileText, Link2 } from 'lucide-react';
import type { RefObject } from 'react';
import type { BacklinkItem } from '../core';
import { formatRelativeTime, getNoteDisplayTitle } from './ui/utils';

export interface BacklinksSectionProps {
  backlinks: BacklinkItem[];
  expanded: boolean;
  onToggleExpanded: () => void;
  onOpenBacklink: (item: BacklinkItem) => void;
  sectionRef?: RefObject<HTMLElement | null>;
}

/**
 * Quiet.md frameless backlinks section rendered at the bottom of NoteCanvas.
 * Renders ZERO DOM nodes when backlinks.length === 0 to keep the paper pure.
 */
export function BacklinksSection({
  backlinks,
  expanded,
  onToggleExpanded,
  onOpenBacklink,
  sectionRef,
}: BacklinksSectionProps) {
  if (backlinks.length === 0) {
    return null;
  }

  return (
    <section
      ref={sectionRef}
      data-testid="backlinks-section"
      aria-label="反向链接"
      className="mt-16 border-t border-[var(--border-faint)] pt-6"
    >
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
    </section>
  );
}
