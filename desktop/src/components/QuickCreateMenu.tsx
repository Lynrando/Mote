import React, { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ChevronRight, FilePlus, Files, Folder, FolderPlus, Layers, Shapes } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { formatShortcutDisplay } from '../utils/shortcuts';
import { Collapsible } from './Collapsible';

export interface QuickCreateMenuProps {
  folderId?: string | null;
  folderName?: string | null;
  onClose: () => void;
  align?: 'left' | 'right';
  /** When supplied, renders via document.body portal anchored to this trigger rect (prevents sidebar scroll clipping). */
  anchorRect?: DOMRect | null;
  /** Optional callback invoked after creating a folder directly via API (e.g. to expand & inline-rename in Sidebar). */
  onFolderCreated?: (folder: { id: string; name: string; parent_id: string | null }) => void;
}

export function QuickCreateMenu({
  folderId,
  folderName,
  onClose,
  align = 'right',
  anchorRect,
  onFolderCreated,
}: QuickCreateMenuProps) {
  const {
    api,
    workspace,
    prefs,
    route,
    navigate,
    refreshWorkspace,
    pushToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
  } = useWorkspace();

  const [tplOpen, setTplOpen] = useState(false);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [portalPos, setPortalPos] = useState<{ left: number; top: number } | null>(null);

  const noteTemplates = (workspace?.note_templates || workspace?.templates || []).filter((t) => !t.database_id);
  const currentHomeFolderId = route.kind === 'home' ? route.folderId ?? null : null;
  const effectiveFolderId = folderId !== undefined ? folderId : currentHomeFolderId;
  const resolvedFolderName =
    folderName ??
    (effectiveFolderId ? workspace?.folders.find((f) => f.id === effectiveFolderId && !f.deleted_at)?.name ?? null : null);
  const newNoteShortcut = formatShortcutDisplay('new_note', prefs.shortcuts);

  const menuWidth = 252;

  useLayoutEffect(() => {
    if (!anchorRect) {
      setPortalPos(null);
      return;
    }
    const pad = 12;
    const estH = menuRef.current?.offsetHeight || (resolvedFolderName ? 228 : 204);
    let left = align === 'left' ? anchorRect.left : anchorRect.right - menuWidth;
    left = Math.max(pad, Math.min(left, window.innerWidth - menuWidth - pad));
    let top = anchorRect.bottom + 8;
    if (top + estH > window.innerHeight - pad) {
      top = Math.max(pad, anchorRect.top - estH - 8);
    }
    setPortalPos({ left, top });
  }, [align, anchorRect, resolvedFolderName, tplOpen]);

  // Dismiss on outside mousedown or Esc when portaled
  useEffect(() => {
    if (!anchorRect) return;
    const onDown = (e: MouseEvent) => {
      if (menuRef.current && !menuRef.current.contains(e.target as Node)) {
        onClose();
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [anchorRect, onClose]);

  const handleCreateFolder = async () => {
    onClose();
    // If we are currently viewing the exact target folder (or Workspace root) in HomeView,
    // use HomeView's instant inline folder draft card!
    if (route.kind === 'home' && effectiveFolderId === currentHomeFolderId && !onFolderCreated) {
      window.dispatchEvent(new CustomEvent('mote:new-folder-draft'));
      return;
    }
    try {
      const created = await api.createFolder({ name: 'New Folder', parent_id: effectiveFolderId });
      await refreshWorkspace();
      if (onFolderCreated) {
        onFolderCreated({ id: created.id, name: created.name, parent_id: created.parent_id ?? null });
      } else {
        navigate({ kind: 'home', folderId: created.id });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Create folder failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const tiles: Array<{
    id: 'note' | 'canvas' | 'folder' | 'collection';
    label: string;
    hint?: string;
    icon: React.ReactNode;
    badgeCls: string;
    onClick: () => void;
  }> = [
    {
      id: 'note',
      label: 'Note',
      hint: newNoteShortcut || undefined,
      icon: <FilePlus className="h-[15px] w-[15px]" />,
      badgeCls: 'bg-blue-500/12 text-blue-600 dark:bg-blue-400/16 dark:text-blue-300',
      onClick: () => {
        onClose();
        void createAndOpenNote({ folderId: effectiveFolderId });
      },
    },
    {
      id: 'canvas',
      label: 'Canvas',
      icon: <Shapes className="h-[15px] w-[15px]" />,
      badgeCls: 'bg-violet-500/12 text-violet-600 dark:bg-violet-400/16 dark:text-violet-300',
      onClick: () => {
        onClose();
        void createAndOpenWhiteboard({ folderId: effectiveFolderId });
      },
    },
    {
      id: 'folder',
      label: 'Folder',
      icon: <FolderPlus className="h-[15px] w-[15px]" />,
      badgeCls: 'bg-amber-500/14 text-amber-600 dark:bg-amber-400/16 dark:text-amber-300',
      onClick: () => void handleCreateFolder(),
    },
    {
      id: 'collection',
      label: 'Collection',
      icon: <Layers className="h-[15px] w-[15px]" />,
      badgeCls: 'bg-emerald-500/12 text-emerald-600 dark:bg-emerald-400/16 dark:text-emerald-300',
      onClick: () => {
        onClose();
        void createAndOpenCollection({ folderId: effectiveFolderId });
      },
    },
  ];

  const content = (
    <div
      ref={menuRef}
      role="menu"
      aria-label={resolvedFolderName ? `Create in ${resolvedFolderName}` : 'Create new item'}
      data-testid="quick-create-menu"
      onMouseDown={(e) => e.stopPropagation()}
      style={
        anchorRect
          ? {
              width: menuWidth,
              left: portalPos?.left ?? Math.max(12, anchorRect.right - menuWidth),
              top: portalPos?.top ?? anchorRect.bottom + 8,
            }
          : { width: menuWidth }
      }
      className={`mote-glass-popover mote-pop-in z-[75] rounded-[18px] p-2 text-[13px] ${
        anchorRect ? 'fixed' : `absolute top-full mt-2 ${align === 'left' ? 'left-0' : 'right-0'}`
      }`}
    >
      {/* Contextual destination header when creating inside a specific folder */}
      {resolvedFolderName && (
        <div className="mb-1.5 flex items-center gap-1.5 px-1.5 pt-0.5 text-[11px] font-medium text-[var(--mote-muted)]">
          <Folder className="h-3 w-3 shrink-0 opacity-75" />
          <span className="truncate">In {resolvedFolderName}</span>
        </div>
      )}

      {/* Equal 2×2 Four-Citizen Creation Grid: Note, Canvas, Folder, Collection */}
      <div className="grid grid-cols-2 gap-1.5">
        {tiles.map((item) => (
          <button
            key={item.id}
            type="button"
            role="menuitem"
            data-testid={`quick-create-${item.id}`}
            onClick={item.onClick}
            className="mote-pressable group flex flex-col items-start gap-1.5 rounded-[12px] border border-transparent bg-black/[0.025] px-2.5 py-2 text-left transition-colors hover:border-[var(--mote-border-strong)] hover:bg-[var(--mote-wash-hover)] dark:bg-white/[0.035] cursor-pointer"
          >
            <div className="flex w-full items-center justify-between gap-1">
              <span className={`inline-flex h-[26px] w-[26px] items-center justify-center rounded-[8px] ${item.badgeCls}`}>
                {item.icon}
              </span>
              {item.hint && (
                <span className="text-[10px] font-medium text-[var(--mote-muted)] opacity-80">{item.hint}</span>
              )}
            </div>
            <span className="text-[12.5px] font-medium text-[var(--mote-fg)]">{item.label}</span>
          </button>
        ))}
      </div>

      {noteTemplates.length > 0 && (
        <>
          <div className="my-2 border-t border-[var(--mote-border)]" />
          <div>
            <button
              type="button"
              onClick={() => setTplOpen((v) => !v)}
              className="flex h-[30px] w-full items-center justify-between rounded-[10px] px-2 text-[12.5px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <Files className="h-[14px] w-[14px] text-[var(--mote-muted)]" />
                <span>From template</span>
              </span>
              <ChevronRight className={`h-3.5 w-3.5 text-[var(--mote-muted)] transition-transform ${tplOpen ? 'rotate-90' : ''}`} />
            </button>
            <Collapsible open={tplOpen}>
              <div className="mt-1 ml-2.5 max-h-40 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2">
                {noteTemplates.map((tpl) => (
                  <button
                    key={tpl.id}
                    type="button"
                    onClick={async () => {
                      onClose();
                      try {
                        const created = await api.instantiateTemplate(tpl.id, { folder_id: effectiveFolderId });
                        await refreshWorkspace();
                        navigate({ kind: 'note', noteId: created.id });
                      } catch (err) {
                        pushToast({
                          kind: 'error',
                          message: `Create from template failed: ${err instanceof Error ? err.message : String(err)}`,
                        });
                      }
                    }}
                    className="block w-full truncate rounded-[8px] px-2 py-1 text-left text-[12px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    {tpl.name}
                  </button>
                ))}
              </div>
            </Collapsible>
          </div>
        </>
      )}
    </div>
  );

  if (anchorRect && typeof document !== 'undefined') {
    return createPortal(content, document.body);
  }
  return content;
}
