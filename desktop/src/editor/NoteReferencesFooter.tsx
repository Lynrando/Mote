import { useState } from 'react';
import type { JSONContent } from '@tiptap/react';
import type { Node as ProseMirrorNode } from '@tiptap/pm/model';
import { ChevronDown, Share2 } from 'lucide-react';
import type { AppRoute, BacklinkItem, UnlinkedMention } from '../types/mote';
import { Collapsible } from '../components/Collapsible';
import { useGlidingIndicator } from '../hooks/useGlidingIndicator';

export interface DocHeadingItem {
  text: string;
  level: number;
  pos: number;
}

export interface RawOutgoingRef {
  noteId: string;
  fallbackLabel: string;
  heading?: string;
}

export interface ResolvedOutgoingRef {
  noteId: string;
  title: string;
  heading?: string;
}

function readLinkTargetId(attrs: Record<string, unknown> | undefined | null): string {
  if (!attrs) return '';
  if (typeof attrs.targetId === 'string' && attrs.targetId) return attrs.targetId;
  if (typeof attrs.noteId === 'string' && attrs.noteId) return attrs.noteId;
  return '';
}

export function extractRawOutgoingRefsFromJSON(doc: JSONContent | undefined): RawOutgoingRef[] {
  const seen = new Set<string>();
  const out: RawOutgoingRef[] = [];
  const walk = (n: JSONContent | undefined) => {
    if (!n) return;
    if (n.type === 'noteLink' || n.type === 'moteEmbed') {
      const id = readLinkTargetId(n.attrs);
      if (id && !seen.has(id)) {
        seen.add(id);
        out.push({
          noteId: id,
          fallbackLabel: String(n.attrs?.label || n.attrs?.target || n.attrs?.rawTarget || 'Untitled'),
          heading: typeof n.attrs?.heading === 'string' && n.attrs.heading ? n.attrs.heading : undefined,
        });
      }
    }
    if (Array.isArray(n.content)) {
      for (const c of n.content) walk(c);
    }
  };
  walk(doc);
  return out;
}

export function extractDocOutlineAndLinks(doc: ProseMirrorNode): {
  headings: DocHeadingItem[];
  outgoingRefs: RawOutgoingRef[];
} {
  const headings: DocHeadingItem[] = [];
  const outgoingRefs: RawOutgoingRef[] = [];
  const seenLinks = new Set<string>();

  doc.descendants((node, pos) => {
    if (node.type.name === 'heading') {
      const text = node.textContent.trim();
      if (text) headings.push({ text, level: Number(node.attrs.level || 1), pos });
    } else if (node.type.name === 'toggleHeading') {
      const summary = node.firstChild?.textContent.trim();
      if (summary) headings.push({ text: summary, level: Number(node.attrs.level || 2), pos });
    } else if (node.type.name === 'noteLink' || node.type.name === 'moteEmbed') {
      const id = readLinkTargetId(node.attrs);
      if (id && !seenLinks.has(id)) {
        seenLinks.add(id);
        outgoingRefs.push({
          noteId: id,
          fallbackLabel: String(node.attrs.label || node.attrs.target || node.attrs.rawTarget || 'Untitled'),
          heading: typeof node.attrs.heading === 'string' && node.attrs.heading ? node.attrs.heading : undefined,
        });
      }
    }
  });

  return { headings, outgoingRefs };
}

export function areRawOutgoingRefsEqual(a: RawOutgoingRef[], b: RawOutgoingRef[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i].noteId !== b[i].noteId || a[i].fallbackLabel !== b[i].fallbackLabel || a[i].heading !== b[i].heading) {
      return false;
    }
  }
  return true;
}

export function NoteReferencesFooter({
  noteId,
  backlinks,
  outgoingRefs,
  unlinked,
  onNavigate,
  onLinkMention,
}: {
  noteId: string;
  backlinks: readonly BacklinkItem[];
  outgoingRefs: readonly ResolvedOutgoingRef[];
  unlinked: readonly UnlinkedMention[];
  onNavigate: (route: AppRoute, opts?: { split?: boolean }) => void;
  onLinkMention: (mention: UnlinkedMention) => Promise<void>;
}) {
  const [refsTab, setRefsTab] = useState<'backlinks' | 'references' | 'unlinked'>('backlinks');
  const [refsOpen, setRefsOpen] = useState(true);

  const {
    containerRef: refsTabBarRef,
    registerItem: registerRefsTabBtn,
    indicator: refsTabIndicator,
  } = useGlidingIndicator<'backlinks' | 'references' | 'unlinked'>(
    refsTab,
    [backlinks.length, outgoingRefs.length, unlinked.length],
    noteId,
  );

  if (backlinks.length === 0 && outgoingRefs.length === 0 && unlinked.length === 0) {
    return null;
  }

  return (
    <div className="mote-no-print mt-14 border-t border-[var(--mote-border)] pt-2 pb-2">
      <div className="flex h-[40px] items-center justify-between gap-2">
        <div ref={refsTabBarRef} className="relative flex items-center gap-4">
          {refsTabIndicator && (
            <span
              aria-hidden="true"
              style={{
                width: `${refsTabIndicator.width}px`,
                transform: `translate3d(${refsTabIndicator.left}px, 0, 0)`,
                transition: refsTabIndicator.animate
                  ? 'transform var(--mote-dur-normal) var(--mote-ease-spring), width var(--mote-dur-normal) var(--mote-ease-spring)'
                  : 'none',
              }}
              className="pointer-events-none absolute bottom-0 left-0 h-[1.75px] rounded-full bg-[var(--mote-accent)]"
            />
          )}
          {(
            [
              ['backlinks', `Backlinks (${backlinks.length})`],
              ['references', `References (${outgoingRefs.length})`],
              ['unlinked', `Unlinked (${unlinked.length})`],
            ] as const
          ).map(([id, lbl]) => (
            <button
              key={id}
              ref={registerRefsTabBtn(id)}
              type="button"
              onClick={() => {
                setRefsTab(id);
                setRefsOpen(true);
              }}
              className={`relative h-[40px] text-[12.5px] font-medium cursor-pointer ${
                refsTab === id ? 'text-[var(--mote-fg)]' : 'text-[var(--mote-muted)] hover:text-[var(--mote-fg)]'
              }`}
            >
              {lbl}
              {!refsTabIndicator && refsTab === id && (
                <span className="absolute right-0 bottom-0 left-0 h-[1.75px] rounded-full bg-[var(--mote-accent)]" />
              )}
            </button>
          ))}
        </div>
        <div className="flex items-center gap-1">
          <button
            type="button"
            title="Open Local Graph (⌘-click for Split View)"
            onClick={(e) => onNavigate({ kind: 'graph', focusId: noteId }, { split: e.metaKey || e.ctrlKey })}
            className="inline-flex h-[26px] items-center gap-1 rounded-full px-2 text-[11.5px] font-medium text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <Share2 className="h-3.5 w-3.5" />
            <span>Local Graph</span>
          </button>
          <button
            type="button"
            title={refsOpen ? 'Collapse references' : 'Expand references'}
            onClick={() => setRefsOpen((v) => !v)}
            className="inline-flex h-[26px] w-[26px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
          >
            <ChevronDown className={`h-3.5 w-3.5 transition-transform ${refsOpen ? '' : '-rotate-90'}`} />
          </button>
        </div>
      </div>

      <Collapsible open={refsOpen}>
        <div key={refsTab} className="mote-view-in mt-1 space-y-0.5">
          {refsTab === 'backlinks' &&
            (backlinks.length === 0 ? (
              <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No backlinks yet.</div>
            ) : (
              backlinks.map((bl, idx) => (
                <button
                  key={`${bl.note_id}-${idx}`}
                  type="button"
                  onClick={(e) =>
                    onNavigate(
                      { kind: 'note', noteId: bl.note_id, heading: bl.heading || undefined },
                      { split: e.metaKey || e.ctrlKey },
                    )
                  }
                  className="block w-full rounded-[8px] px-2.5 py-2 text-left transition-colors hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <div className="text-[14px] font-medium text-[var(--mote-accent)]">{bl.title || 'Untitled'}</div>
                  {(bl.context || bl.excerpt) && (
                    <p className="mt-0.5 line-clamp-2 text-[12px] text-[var(--mote-muted)]">{bl.context || bl.excerpt}</p>
                  )}
                </button>
              ))
            ))}

          {refsTab === 'references' &&
            (outgoingRefs.length === 0 ? (
              <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No outgoing links in this note.</div>
            ) : (
              outgoingRefs.map((ref) => (
                <button
                  key={ref.noteId}
                  type="button"
                  onClick={(e) =>
                    onNavigate(
                      { kind: 'note', noteId: ref.noteId, heading: ref.heading },
                      { split: e.metaKey || e.ctrlKey },
                    )
                  }
                  className="flex h-[30px] w-full items-center rounded-[8px] px-2.5 text-left text-[14px] font-medium text-[var(--mote-accent)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                >
                  <span className="truncate">{ref.title}</span>
                </button>
              ))
            ))}

          {refsTab === 'unlinked' &&
            (unlinked.length === 0 ? (
              <div className="py-3 text-[12.5px] text-[var(--mote-muted)]">No unlinked mentions found.</div>
            ) : (
              unlinked.map((u) => (
                <div
                  key={u.source_note_id}
                  className="flex items-center justify-between gap-3 rounded-[8px] px-2.5 py-2 transition-colors hover:bg-[var(--mote-wash-hover)]"
                >
                  <div className="min-w-0">
                    <div className="truncate text-[14px] font-medium text-[var(--mote-accent)]">
                      {u.source_title || 'Untitled'}
                    </div>
                    <p className="truncate text-[12px] text-[var(--mote-muted)]">{u.context}</p>
                  </div>
                  <button
                    type="button"
                    onClick={() => void onLinkMention(u)}
                    className="shrink-0 rounded-full border border-[var(--mote-border-strong)] px-2.5 py-0.5 text-[11.5px] font-medium text-[var(--mote-fg)] hover:bg-[var(--mote-wash-active)] cursor-pointer"
                  >
                    Link
                  </button>
                </div>
              ))
            ))}
        </div>
      </Collapsible>
    </div>
  );
}
