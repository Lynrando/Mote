import React, { useEffect, useState } from 'react';
import { FileText, Folder, Layers, Shapes } from 'lucide-react';
import type { MoteApiClient } from '../../api/client';
import { AlertDialog } from '../../components/AlertDialog';
import type { ToastItem } from '../../components/ToastHost';
import type { WorkspaceSnapshot } from '../../types/mote';
import { formatRelativeTime } from '../../utils/format';
import {
  deleteWorkspaceEntity,
  restoreWorkspaceEntity,
  type WorkspaceEntityKind,
} from '../../utils/workspaceSelectors';
import { BTN_GHOST_XS } from './SettingsPrimitives';

export interface TrashedWorkspaceItem {
  kind: WorkspaceEntityKind;
  id: string;
  label: string;
  kindLabel: string;
  deletedAt: number;
}

export function collectTrashedWorkspaceItems(workspace: WorkspaceSnapshot | null | undefined): TrashedWorkspaceItem[] {
  const out: TrashedWorkspaceItem[] = [];
  for (const n of workspace?.notes || []) {
    if (n.deleted_at && !n.effective_hidden) {
      out.push({ kind: 'note', id: n.id, label: n.title || 'Untitled', kindLabel: 'Note', deletedAt: n.deleted_at });
    }
  }
  const seenWb = new Set<string>();
  for (const w of [...(workspace?.deleted_whiteboards || []), ...(workspace?.whiteboards || [])]) {
    if (!w.deleted_at || w.hidden_at || seenWb.has(w.id)) continue;
    seenWb.add(w.id);
    out.push({ kind: 'whiteboard', id: w.id, label: w.title || 'Untitled Canvas', kindLabel: 'Canvas', deletedAt: w.deleted_at });
  }
  for (const d of workspace?.databases || []) {
    if (d.deleted_at && !d.hidden_at) {
      out.push({ kind: 'collection', id: d.id, label: d.name || 'Untitled Collection', kindLabel: 'Collection', deletedAt: d.deleted_at });
    }
  }
  for (const f of workspace?.folders || []) {
    if (f.deleted_at && !f.effective_hidden) {
      out.push({ kind: 'folder', id: f.id, label: f.name || 'Untitled Folder', kindLabel: 'Folder', deletedAt: f.deleted_at });
    }
  }
  out.sort((a, b) => b.deletedAt - a.deletedAt);
  return out;
}

export function TrashTab({
  api,
  trashedItems,
  refreshWorkspace,
  pushToast,
  onDialogOpenChange,
}: {
  api: MoteApiClient;
  trashedItems: TrashedWorkspaceItem[];
  refreshWorkspace: () => Promise<void>;
  pushToast: (t: Omit<ToastItem, 'id'>) => void;
  onDialogOpenChange?: (open: boolean) => void;
}) {
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false);
  const [confirmPermanentItem, setConfirmPermanentItem] = useState<{
    kind: WorkspaceEntityKind;
    id: string;
    label: string;
  } | null>(null);
  const [trashBusy, setTrashBusy] = useState(false);

  useEffect(() => {
    onDialogOpenChange?.(Boolean(confirmEmptyTrash || confirmPermanentItem));
    return () => onDialogOpenChange?.(false);
  }, [confirmEmptyTrash, confirmPermanentItem, onDialogOpenChange]);

  const trashTotal = trashedItems.length;

  return (
    <>
      <div key="trash" className="mote-card mote-view-in overflow-hidden rounded-[22px]">
        {trashTotal === 0 ? (
          <div className="flex flex-col items-center justify-center gap-[4px] px-[18px] py-[32px] text-center">
            <div className="text-[14px] font-medium text-[var(--mote-fg)]">Trash is empty</div>
            <div className="text-[12px] text-[var(--mote-muted)]">
              Deleted items stay here until you restore or remove them permanently.
            </div>
          </div>
        ) : (
          <>
            <div className="flex items-center justify-between gap-[12px] border-b border-[var(--mote-border)] px-[18px] py-[10px]">
              <span className="text-[12px] text-[var(--mote-muted)]">
                {trashTotal} {trashTotal === 1 ? 'item' : 'items'} · Kept until you restore or remove them permanently.
              </span>
              <button
                type="button"
                onClick={() => setConfirmEmptyTrash(true)}
                className="inline-flex h-[24px] shrink-0 items-center rounded-[8px] bg-red-500/10 px-[8px] text-[12px] font-medium text-[var(--mote-danger)] transition-colors hover:bg-red-500/18 cursor-pointer"
              >
                Empty Trash
              </button>
            </div>

            <div className="divide-y divide-[var(--mote-border)]">
              {trashedItems.map((item) => {
                const Icon =
                  item.kind === 'note'
                    ? FileText
                    : item.kind === 'whiteboard'
                      ? Shapes
                      : item.kind === 'collection'
                        ? Layers
                        : Folder;
                return (
                  <div key={`${item.kind}:${item.id}`} className="flex items-center justify-between gap-[12px] px-[18px] py-[11px]">
                    <div className="flex min-w-0 items-center gap-[11px]">
                      <div className="flex h-[28px] w-[28px] shrink-0 items-center justify-center rounded-[8px] bg-[var(--mote-surface-subtle)] text-[var(--mote-muted)]">
                        <Icon className="h-[14px] w-[14px]" />
                      </div>
                      <div className="min-w-0">
                        <div className="truncate text-[13px] font-medium text-[var(--mote-fg)]">{item.label}</div>
                        <div className="text-[11px] text-[var(--mote-muted)]">
                          {item.kindLabel}
                          {item.deletedAt ? ` · Deleted ${formatRelativeTime(item.deletedAt)}` : ''}
                        </div>
                      </div>
                    </div>

                    <div className="flex shrink-0 items-center gap-[6px]">
                      <button
                        type="button"
                        onClick={async () => {
                          try {
                            await restoreWorkspaceEntity(api, item.kind, item.id);
                            await refreshWorkspace();
                            pushToast({ kind: 'success', message: `Restored "${item.label}"` });
                          } catch (err) {
                            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
                          }
                        }}
                        className={BTN_GHOST_XS}
                      >
                        Restore
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirmPermanentItem({ kind: item.kind, id: item.id, label: item.label })}
                        className="inline-flex h-[24px] shrink-0 items-center rounded-[8px] px-[8px] text-[12px] font-medium text-[var(--mote-muted)] transition-colors hover:bg-red-500/10 hover:text-[var(--mote-danger)] cursor-pointer"
                      >
                        Delete permanently
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </>
        )}
      </div>

      <AlertDialog
        open={confirmEmptyTrash}
        title="Empty Trash?"
        description={`Permanently delete ${trashTotal} ${trashTotal === 1 ? 'item' : 'items'} in Trash? This action cannot be undone.`}
        confirmLabel="Delete permanently"
        busy={trashBusy}
        onCancel={() => setConfirmEmptyTrash(false)}
        onConfirm={async () => {
          setTrashBusy(true);
          try {
            await api.emptyTrash();
            await refreshWorkspace();
            setConfirmEmptyTrash(false);
            pushToast({ kind: 'info', message: 'Trash emptied' });
          } catch (err) {
            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
          } finally {
            setTrashBusy(false);
          }
        }}
      />

      <AlertDialog
        open={Boolean(confirmPermanentItem)}
        title={`Delete ${confirmPermanentItem?.kind || 'item'} permanently?`}
        description={`"${confirmPermanentItem?.label || ''}" will be permanently removed and cannot be recovered.`}
        confirmLabel="Delete permanently"
        busy={trashBusy}
        onCancel={() => setConfirmPermanentItem(null)}
        onConfirm={async () => {
          if (!confirmPermanentItem) return;
          setTrashBusy(true);
          try {
            const { kind, id, label } = confirmPermanentItem;
            await deleteWorkspaceEntity(api, kind, id, true);
            await refreshWorkspace();
            setConfirmPermanentItem(null);
            pushToast({ kind: 'info', message: `Permanently deleted "${label}"` });
          } catch (err) {
            pushToast({ kind: 'error', message: err instanceof Error ? err.message : String(err) });
          } finally {
            setTrashBusy(false);
          }
        }}
      />
    </>
  );
}
