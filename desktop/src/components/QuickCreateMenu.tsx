import React, { useState } from 'react';
import { ChevronRight, FilePlus, Files, FolderPlus, Layers, Shapes } from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { modKey } from '../utils/format';

export function QuickCreateMenu({
  folderId = null,
  onClose,
  align = 'right',
}: {
  folderId?: string | null;
  onClose: () => void;
  align?: 'left' | 'right';
}) {
  const {
    api,
    workspace,
    route,
    navigate,
    refreshWorkspace,
    pushToast,
    createAndOpenNote,
    createAndOpenCollection,
    createAndOpenWhiteboard,
  } = useWorkspace();

  const [tplOpen, setTplOpen] = useState(false);
  const noteTemplates = (workspace?.note_templates || workspace?.templates || []).filter((t) => !t.database_id);
  const effectiveFolderId = folderId ?? (route.kind === 'home' ? route.folderId ?? null : null);

  return (
    <div
      onMouseDown={(e) => e.stopPropagation()}
      className={`mote-glass mote-pop-in absolute top-full z-50 mt-2 w-[224px] rounded-[18px] p-1.5 text-[13px] ${
        align === 'left' ? 'left-0' : 'right-0'
      }`}
    >
      {/* Primary highlighted New Note row (34px, accent-tinted) */}
      <button
        type="button"
        onClick={() => {
          onClose();
          void createAndOpenNote({ folderId: effectiveFolderId });
        }}
        className="flex h-[34px] w-full items-center justify-between rounded-[11px] bg-[var(--mote-accent-soft)] px-2.5 font-medium text-[var(--mote-accent)] hover:brightness-95 cursor-pointer"
      >
        <span className="inline-flex items-center gap-2">
          <FilePlus className="h-[15px] w-[15px]" />
          <span>New Note</span>
        </span>
        <span className="text-[11px] font-medium opacity-75">{modKey('CmdOrCtrl+N')}</span>
      </button>

      <div className="my-1.5 border-t border-[var(--mote-border)]" />

      {/* Unprefixed monochrome secondary creation items in exact main order: Folder, Canvas, Collection */}
      <button
        type="button"
        onClick={async () => {
          onClose();
          if (route.kind === 'home' && !folderId) {
            window.dispatchEvent(new CustomEvent('mote:new-folder-draft'));
            return;
          }
          try {
            const created = await api.createFolder({ name: 'New Folder', parent_id: effectiveFolderId });
            await refreshWorkspace();
            navigate({ kind: 'home', folderId: created.id });
          } catch (err) {
            pushToast({ kind: 'error', message: `Create folder failed: ${err instanceof Error ? err.message : String(err)}` });
          }
        }}
        className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <FolderPlus className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
        <span>Folder</span>
      </button>

      <button
        type="button"
        onClick={() => {
          onClose();
          void createAndOpenWhiteboard({ folderId: effectiveFolderId });
        }}
        className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <Shapes className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
        <span>Canvas</span>
      </button>

      <button
        type="button"
        onClick={() => {
          onClose();
          void createAndOpenCollection({ folderId: effectiveFolderId });
        }}
        className="flex h-[30px] w-full items-center gap-2 rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
      >
        <Layers className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
        <span>Collection</span>
      </button>

      {noteTemplates.length > 0 && (
        <>
          <div className="my-1.5 border-t border-[var(--mote-border)]" />
          <div className="relative">
            <button
              type="button"
              onClick={() => setTplOpen((v) => !v)}
              className="flex h-[30px] w-full items-center justify-between rounded-[10px] px-2.5 text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
            >
              <span className="inline-flex items-center gap-2">
                <Files className="h-[14.5px] w-[14.5px] text-[var(--mote-muted)]" />
                <span>From template</span>
              </span>
              <ChevronRight className={`h-3.5 w-3.5 text-[var(--mote-muted)] transition-transform ${tplOpen ? 'rotate-90' : ''}`} />
            </button>
            {tplOpen && (
              <div className="mt-1 max-h-40 space-y-0.5 overflow-y-auto border-l border-[var(--mote-border)] pl-2 ml-3">
                {noteTemplates.map((tpl) => (
                  <button
                    key={tpl.id}
                    type="button"
                    onClick={async () => {
                      onClose();
                      const created = await api.instantiateTemplate(tpl.id, { folder_id: effectiveFolderId });
                      await refreshWorkspace();
                      navigate({ kind: 'note', noteId: created.id });
                    }}
                    className="block w-full truncate rounded-[8px] px-2 py-1 text-left text-[12px] text-[var(--mote-fg)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
                  >
                    {tpl.name}
                  </button>
                ))}
              </div>
            )}
          </div>
        </>
      )}
    </div>
  );
}
