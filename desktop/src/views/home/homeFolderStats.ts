import type { Database, FolderInfo, NoteSummary, WhiteboardSummary, WorkspaceSnapshot } from '../../types/mote';
import { collectSubtreeFolderIds } from '../../utils/workspaceSelectors';

export interface FolderPreviewStats {
  total: number;
  countLabel: string;
  hasFolders: boolean;
  hasCols: boolean;
  hasBoards: boolean;
  sheetCount: number;
  previewKind: 'note' | 'col' | 'board' | 'subfolders' | 'empty';
  previewTitle: string;
  previewExcerpt: string;
  previewNoteId: string | null;
  previewNoteUpdatedAt: number;
  previewColRows: string[];
  previewBoardSvg: string;
  previewSubfolders: Array<{ name: string; count: number }>;
}

export const EMPTY_FOLDER_STATS: FolderPreviewStats = {
  total: 0,
  countLabel: '0 items',
  hasFolders: false,
  hasCols: false,
  hasBoards: false,
  sheetCount: 0,
  previewKind: 'empty',
  previewTitle: '',
  previewExcerpt: '',
  previewNoteId: null,
  previewNoteUpdatedAt: 0,
  previewColRows: [],
  previewBoardSvg: '',
  previewSubfolders: [],
};

type FolderPreviewCandidate =
  | { kind: 'note'; ts: number; note: NoteSummary }
  | { kind: 'col'; ts: number; col: Database }
  | { kind: 'board'; ts: number; board: WhiteboardSummary };

function buildCandidates(
  notes: NoteSummary[],
  cols: Database[],
  boards: WhiteboardSummary[],
): FolderPreviewCandidate[] {
  return [
    ...notes.map((note) => ({ kind: 'note' as const, ts: note.updated_at || note.created_at || 0, note })),
    ...cols.map((col) => ({ kind: 'col' as const, ts: col.updated_at || col.created_at || 0, col })),
    ...boards.map((board) => ({ kind: 'board' as const, ts: board.updated_at || board.created_at || 0, board })),
  ];
}

export function computeFolderStatsById(
  subfolders: readonly FolderInfo[],
  workspace: WorkspaceSnapshot | null | undefined,
): Map<string, FolderPreviewStats> {
  const out = new Map<string, FolderPreviewStats>();
  if (subfolders.length === 0) return out;

  const allNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && !n.effective_hidden && !n.database_id);
  const allColNotes = (workspace?.notes || []).filter((n) => !n.deleted_at && Boolean(n.database_id));
  const allBoards = (workspace?.whiteboards || []).filter((w) => !w.deleted_at && !w.is_embedded && !w.hidden_at);
  const allCols = (workspace?.databases || []).filter((d) => !d.deleted_at && !d.hidden_at);
  const allFolders = (workspace?.folders || []).filter((f) => !f.deleted_at && !f.effective_hidden);

  const countDocsRecursive = (rootId: string): number => {
    const ids = collectSubtreeFolderIds(rootId, allFolders);
    let c = 0;
    for (const n of allNotes) if (n.folder_id && ids.has(n.folder_id)) c++;
    for (const b of allBoards) if (b.folder_id && ids.has(b.folder_id)) c++;
    for (const d of allCols) if (d.folder_id && ids.has(d.folder_id)) c++;
    return c;
  };

  for (const f of subfolders) {
    const fid = f.id;
    const subtreeIds = collectSubtreeFolderIds(fid, allFolders);
    const subNotes = allNotes.filter((n) => n.folder_id && subtreeIds.has(n.folder_id));
    const subBoards = allBoards.filter((w) => w.folder_id && subtreeIds.has(w.folder_id));
    const subCols = allCols.filter((d) => d.folder_id && subtreeIds.has(d.folder_id));
    const directFolders = allFolders.filter((cf) => cf.parent_id === fid);

    const docTotal = subNotes.length + subBoards.length + subCols.length;
    const total = docTotal > 0 ? docTotal : directFolders.length;
    const countLabel =
      docTotal > 0
        ? `${docTotal} ${docTotal === 1 ? 'item' : 'items'}`
        : directFolders.length > 0
          ? `${directFolders.length} ${directFolders.length === 1 ? 'folder' : 'folders'}`
          : '0 items';

    const directNotes = allNotes.filter((n) => n.folder_id === fid);
    const directBoards = allBoards.filter((w) => w.folder_id === fid);
    const directCols = allCols.filter((d) => d.folder_id === fid);

    // Pick newest candidate across direct children first, falling back to recursive descendants (1:1 folder_card.go)
    const directCands = buildCandidates(directNotes, directCols, directBoards);
    const pool = directCands.length > 0 ? directCands : buildCandidates(subNotes, subCols, subBoards);
    pool.sort((a, b) => b.ts - a.ts);
    const best = pool[0];

    const base = {
      ...EMPTY_FOLDER_STATS,
      total,
      countLabel,
      hasFolders: directFolders.length > 0,
      hasCols: subCols.length > 0,
      hasBoards: subBoards.length > 0,
      sheetCount: Math.min(3, Math.max(1, total)),
    };

    if (best?.kind === 'note') {
      out.set(fid, {
        ...base,
        previewKind: 'note',
        previewTitle: best.note.title || 'Untitled',
        previewExcerpt: best.note.excerpt || '',
        previewNoteId: best.note.id,
        previewNoteUpdatedAt: best.note.updated_at || best.note.created_at || 0,
      });
    } else if (best?.kind === 'col') {
      const rows = allColNotes
        .filter((n) => n.database_id === best.col.id)
        .slice(0, 3)
        .map((n) => n.title || 'Untitled');
      out.set(fid, {
        ...base,
        previewKind: 'col',
        previewTitle: best.col.name,
        previewColRows: rows,
      });
    } else if (best?.kind === 'board') {
      out.set(fid, {
        ...base,
        previewKind: 'board',
        previewTitle: best.board.title || 'Untitled Canvas',
        previewBoardSvg: best.board.thumbnail_svg || '',
      });
    } else if (directFolders.length > 0) {
      out.set(fid, {
        ...EMPTY_FOLDER_STATS,
        total,
        countLabel,
        hasFolders: true,
        sheetCount: Math.min(3, directFolders.length),
        previewKind: 'subfolders',
        previewTitle: directFolders[0].name,
        previewSubfolders: directFolders.slice(0, 3).map((sf) => ({
          name: sf.name,
          count: countDocsRecursive(sf.id),
        })),
      });
    } else {
      out.set(fid, EMPTY_FOLDER_STATS);
    }
  }
  return out;
}
