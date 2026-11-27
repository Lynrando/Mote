import { useCallback, useRef, useState, type CSSProperties } from 'react';
import type { Node as PMNode } from '@tiptap/pm/model';
import { TextSelection } from '@tiptap/pm/state';
import {
  Node,
  NodeViewContent,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type Editor,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { Columns2, Plus, Rows3 } from 'lucide-react';

export const MIN_COLUMNS = 2;
export const MAX_COLUMNS = 4;
export const MIN_COLUMN_WIDTH_PCT = 15;
const COLUMN_GAP_PX = 16;

function roundPct(value: number): number {
  return Math.round(value * 100) / 100;
}

export function clampColumnCount(raw: unknown): number {
  const n = Math.round(Number(raw));
  if (!Number.isFinite(n)) return MIN_COLUMNS;
  return Math.max(MIN_COLUMNS, Math.min(MAX_COLUMNS, n));
}

export function parseColumnWidth(raw: unknown): number | null {
  if (raw === null || raw === undefined || raw === '') return null;
  const n = Number(raw);
  if (!Number.isFinite(n) || n <= 0) return null;
  return roundPct(Math.max(MIN_COLUMN_WIDTH_PCT, Math.min(100 - MIN_COLUMN_WIDTH_PCT, n)));
}

export function computeEqualColumnWidths(count: number): number[] {
  const safeCount = clampColumnCount(count);
  const widths: number[] = [];
  let sum = 0;
  for (let i = 0; i < safeCount; i += 1) {
    if (i === safeCount - 1) {
      widths.push(roundPct(100 - sum));
    } else {
      const w = roundPct(100 / safeCount);
      widths.push(w);
      sum += w;
    }
  }
  return widths;
}

export function computeNormalizedColumnWidths(columnListNode: PMNode): number[] {
  const count = columnListNode.childCount;
  if (count <= 0) return [];

  const rawWidths: Array<number | null> = [];
  let validCount = 0;
  let validSum = 0;
  for (let i = 0; i < count; i += 1) {
    const col = columnListNode.child(i);
    const parsed = parseColumnWidth(col.attrs.width);
    rawWidths.push(parsed);
    if (parsed !== null) {
      validCount += 1;
      validSum += parsed;
    }
  }

  if (validCount === count && validSum > 0) {
    const normalized: number[] = [];
    let running = 0;
    for (let i = 0; i < count; i += 1) {
      if (i === count - 1) {
        normalized.push(roundPct(Math.max(MIN_COLUMN_WIDTH_PCT, 100 - running)));
      } else {
        const scaled = roundPct((rawWidths[i]! / validSum) * 100);
        normalized.push(scaled);
        running += scaled;
      }
    }
    return normalized;
  }

  return computeEqualColumnWidths(count);
}

/* ============================================================================
 * Multi-Column Commands (Insert, Add Column, Equalize, Resize, Unwrap)
 * ============================================================================ */

export function insertColumns(editor: Editor, count: 2 | 3 | 4 = 2): boolean {
  const { state, view } = editor;
  const colListType = state.schema.nodes.columnList;
  const colType = state.schema.nodes.column;
  const paraType = state.schema.nodes.paragraph;
  if (!colListType || !colType || !paraType) return false;

  const safeCount = clampColumnCount(count);
  const widths = computeEqualColumnWidths(safeCount);
  const cols = widths.map((w) => colType.create({ width: w }, paraType.create()));
  const colListNode = colListType.create({ columns: safeCount }, cols);

  const { $from } = state.selection;
  const isEmptyTopPara =
    $from.depth === 1 &&
    $from.parent.type.name === 'paragraph' &&
    $from.parent.content.size === 0;

  const tr = state.tr;
  let insertedPos = state.selection.from;

  if (isEmptyTopPara) {
    const from = $from.before(1);
    const to = $from.after(1);
    const isLastChild = $from.index(0) === state.doc.childCount - 1;
    const replacement = isLastChild ? [colListNode, paraType.create()] : [colListNode];
    tr.replaceWith(from, to, replacement);
    insertedPos = from;
  } else if ($from.depth >= 1) {
    const insertAt = $from.after(1);
    tr.insert(insertAt, colListNode);
    insertedPos = insertAt;
  } else {
    tr.replaceSelectionWith(colListNode);
  }

  // Place caret inside the first column's first paragraph
  const caretPos = Math.min(insertedPos + 3, tr.doc.content.size);
  tr.setSelection(TextSelection.near(tr.doc.resolve(caretPos)));
  view.dispatch(tr.scrollIntoView());
  editor.commands.focus();
  return true;
}

export function addColumnToList(editor: Editor, listPos: number): boolean {
  const { state, view } = editor;
  const listNode = state.doc.nodeAt(listPos);
  const colType = state.schema.nodes.column;
  const paraType = state.schema.nodes.paragraph;
  if (!listNode || listNode.type.name !== 'columnList' || !colType || !paraType) {
    return false;
  }
  if (listNode.childCount >= MAX_COLUMNS) return false;

  const nextCount = listNode.childCount + 1;
  const widths = computeEqualColumnWidths(nextCount);
  const nextCols: PMNode[] = [];
  for (let i = 0; i < listNode.childCount; i += 1) {
    const existing = listNode.child(i);
    nextCols.push(colType.create({ ...existing.attrs, width: widths[i] }, existing.content));
  }
  nextCols.push(colType.create({ width: widths[nextCount - 1] }, paraType.create()));

  const nextList = listNode.type.create({ ...listNode.attrs, columns: nextCount }, nextCols);
  const tr = state.tr.replaceWith(listPos, listPos + listNode.nodeSize, nextList);

  // Move cursor into the newly appended column
  let newColOffset = listPos + 1;
  for (let i = 0; i < nextCols.length - 1; i += 1) {
    newColOffset += nextCols[i]!.nodeSize;
  }
  const caretPos = Math.min(newColOffset + 2, tr.doc.content.size);
  tr.setSelection(TextSelection.near(tr.doc.resolve(caretPos)));
  view.dispatch(tr.scrollIntoView());
  return true;
}

export function equalizeColumns(editor: Editor, listPos: number): boolean {
  const { state, view } = editor;
  const listNode = state.doc.nodeAt(listPos);
  if (!listNode || listNode.type.name !== 'columnList') return false;

  const count = listNode.childCount;
  const widths = computeEqualColumnWidths(count);
  const tr = state.tr;
  tr.setNodeMarkup(listPos, undefined, { ...listNode.attrs, columns: count });

  let offset = listPos + 1;
  for (let i = 0; i < count; i += 1) {
    const col = listNode.child(i);
    tr.setNodeMarkup(offset, undefined, { ...col.attrs, width: widths[i] });
    offset += col.nodeSize;
  }

  view.dispatch(tr);
  return true;
}

export function resizeColumns(editor: Editor, listPos: number, widths: number[]): boolean {
  const { state, view } = editor;
  const listNode = state.doc.nodeAt(listPos);
  if (!listNode || listNode.type.name !== 'columnList') return false;
  if (widths.length !== listNode.childCount) return false;

  const tr = state.tr;
  tr.setNodeMarkup(listPos, undefined, { ...listNode.attrs, columns: listNode.childCount });

  let offset = listPos + 1;
  for (let i = 0; i < listNode.childCount; i += 1) {
    const col = listNode.child(i);
    tr.setNodeMarkup(offset, undefined, {
      ...col.attrs,
      width: roundPct(widths[i]!),
    });
    offset += col.nodeSize;
  }

  view.dispatch(tr);
  return true;
}

export function unwrapColumnsToSingleColumn(editor: Editor, listPos: number): boolean {
  const { state, view } = editor;
  const listNode = state.doc.nodeAt(listPos);
  const paraType = state.schema.nodes.paragraph;
  if (!listNode || listNode.type.name !== 'columnList' || !paraType) return false;

  const blocks: PMNode[] = [];
  listNode.forEach((col) => {
    col.forEach((child) => {
      blocks.push(child);
    });
  });

  const nonEmptyBlocks = blocks.filter(
    (b) => !(b.type.name === 'paragraph' && b.content.size === 0),
  );
  const finalBlocks = nonEmptyBlocks.length > 0 ? nonEmptyBlocks : [paraType.create()];

  const tr = state.tr.replaceWith(listPos, listPos + listNode.nodeSize, finalBlocks);
  const caretPos = Math.min(listPos + 1, tr.doc.content.size);
  tr.setSelection(TextSelection.near(tr.doc.resolve(caretPos)));
  view.dispatch(tr.scrollIntoView());
  editor.commands.focus();
  return true;
}

/* ============================================================================
 * ColumnList React NodeView (Live Drag Resize + Quiet Hover Micro-Actions)
 * ============================================================================ */

function ColumnListNodeView({ node, editor, getPos, selected }: ReactNodeViewProps) {
  const gridRef = useRef<HTMLDivElement>(null);
  const [dragWidths, setDragWidths] = useState<number[] | null>(null);
  const [activeDivider, setActiveDivider] = useState<number | null>(null);

  const colCount = node.childCount;
  const storedWidths = computeNormalizedColumnWidths(node);
  const effectiveWidths =
    dragWidths && dragWidths.length === colCount ? dragWidths : storedWidths;

  const resolvePos = useCallback((): number | null => {
    if (typeof getPos !== 'function') return null;
    const pos = getPos();
    return typeof pos === 'number' && pos >= 0 ? pos : null;
  }, [getPos]);

  const handleAddColumn = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const pos = resolvePos();
    if (pos !== null) {
      addColumnToList(editor, pos);
    }
  };

  const handleEqualize = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const pos = resolvePos();
    if (pos !== null) {
      equalizeColumns(editor, pos);
    }
  };

  const handleUnwrap = (e: React.MouseEvent) => {
    e.preventDefault();
    e.stopPropagation();
    const pos = resolvePos();
    if (pos !== null) {
      unwrapColumnsToSingleColumn(editor, pos);
    }
  };

  const handleDividerMouseDown = (dividerIndex: number, event: React.MouseEvent) => {
    if (!editor.isEditable) return;
    event.preventDefault();
    event.stopPropagation();

    const pos = resolvePos();
    if (pos === null) return;

    const baseWidths = [...storedWidths];
    if (dividerIndex < 0 || dividerIndex >= baseWidths.length - 1) return;

    const startX = event.clientX;
    const totalGapPx = Math.max(0, colCount - 1) * COLUMN_GAP_PX;
    const rawGridWidth = gridRef.current?.getBoundingClientRect().width || 0;
    const usableWidth = Math.max(rawGridWidth > 0 ? rawGridWidth - totalGapPx : 600, 160);
    const leftBase = baseWidths[dividerIndex]!;
    const rightBase = baseWidths[dividerIndex + 1]!;
    const pairTotal = leftBase + rightBase;
    const minWidth = Math.min(MIN_COLUMN_WIDTH_PCT, pairTotal / 2);

    let latestWidths = [...baseWidths];
    setActiveDivider(dividerIndex);
    setDragWidths(latestWidths);

    const onMouseMove = (moveEvt: MouseEvent) => {
      const deltaPx = moveEvt.clientX - startX;
      const deltaPct = (deltaPx / usableWidth) * 100;
      const nextLeft = roundPct(
        Math.max(minWidth, Math.min(pairTotal - minWidth, leftBase + deltaPct)),
      );
      const nextRight = roundPct(pairTotal - nextLeft);

      latestWidths = [...baseWidths];
      latestWidths[dividerIndex] = nextLeft;
      latestWidths[dividerIndex + 1] = nextRight;
      setDragWidths(latestWidths);
    };

    const onMouseUp = () => {
      document.removeEventListener('mousemove', onMouseMove);
      document.removeEventListener('mouseup', onMouseUp);
      setActiveDivider(null);
      setDragWidths(null);
      const latestPos = resolvePos();
      if (latestPos !== null && !editor.isDestroyed) {
        resizeColumns(editor, latestPos, latestWidths);
      }
    };

    document.addEventListener('mousemove', onMouseMove);
    document.addEventListener('mouseup', onMouseUp);
  };

  const cssVars: Record<string, string> = {};
  effectiveWidths.forEach((w, idx) => {
    cssVars[`--mote-col-${idx}`] = String(w);
  });

  // Compute exact divider positions centered in each 16px gap
  const dividerPositions: number[] = [];
  let cumulative = 0;
  for (let i = 0; i < colCount - 1; i += 1) {
    cumulative += effectiveWidths[i] ?? 100 / colCount;
    dividerPositions.push(cumulative / 100);
  }

  return (
    <NodeViewWrapper
      className={`mote-column-list ${selected ? 'is-selected' : ''} ${
        activeDivider !== null ? 'is-resizing' : ''
      }`}
      data-type="columnList"
      data-columns={String(colCount)}
      style={cssVars as CSSProperties}
    >
      {editor.isEditable && (
        <div
          className="mote-column-toolbar"
          contentEditable={false}
          role="toolbar"
          aria-label="多栏排版操作"
        >
          <button
            type="button"
            className="mote-column-tool-btn"
            data-column-action="add"
            aria-label="加一栏"
            title={colCount >= MAX_COLUMNS ? '最多支持 4 栏' : '加一栏'}
            disabled={colCount >= MAX_COLUMNS}
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleAddColumn}
          >
            <Plus size={12} strokeWidth={2} />
            <span>加一栏</span>
          </button>
          <button
            type="button"
            className="mote-column-tool-btn"
            data-column-action="equalize"
            aria-label="均分宽度"
            title="均分各栏宽度"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleEqualize}
          >
            <Columns2 size={12} strokeWidth={1.8} />
            <span>均分宽度</span>
          </button>
          <button
            type="button"
            className="mote-column-tool-btn"
            data-column-action="unwrap"
            aria-label="拆分为单栏"
            title="拆分为单栏（保留全部内容）"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleUnwrap}
          >
            <Rows3 size={12} strokeWidth={1.8} />
            <span>拆分为单栏</span>
          </button>
        </div>
      )}

      <div className="mote-column-grid" ref={gridRef}>
        <NodeViewContent className="mote-column-list-inner" />

        {editor.isEditable &&
          dividerPositions.map((cumRatio, idx) => (
            <div
              key={idx}
              className={`mote-column-resize-handle ${
                activeDivider === idx ? 'is-dragging' : ''
              }`}
              contentEditable={false}
              role="separator"
              aria-orientation="vertical"
              aria-label={`拖拽调整第 ${idx + 1} 与第 ${idx + 2} 栏宽度`}
              data-divider-index={String(idx)}
              style={{
                left: `calc((100% - ${(colCount - 1) * COLUMN_GAP_PX}px) * ${cumRatio} + ${
                  idx * COLUMN_GAP_PX + COLUMN_GAP_PX / 2
                }px)`,
              }}
              onMouseDown={(e) => handleDividerMouseDown(idx, e)}
              onDoubleClick={handleEqualize}
            >
              <span className="mote-column-resize-bar" aria-hidden="true" />
            </div>
          ))}
      </div>
    </NodeViewWrapper>
  );
}

/* ============================================================================
 * Tiptap Node Extensions (Schema 100% synced with Go internal/tiptap)
 * ============================================================================ */

export const Column = Node.create({
  name: 'column',
  content: 'block+',
  defining: true,
  isolating: true,

  addAttributes() {
    return {
      width: {
        default: null as number | null,
        parseHTML: (el) => parseColumnWidth(el.getAttribute('data-width')),
        renderHTML: (attrs) => {
          const w = parseColumnWidth(attrs.width);
          return w !== null ? { 'data-width': String(w) } : {};
        },
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="column"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'column',
        class: 'mote-column',
      }),
      0,
    ];
  },
});

export const ColumnList = Node.create({
  name: 'columnList',
  group: 'block',
  content: 'column{2,4}',
  defining: true,

  addAttributes() {
    return {
      columns: {
        default: 2,
        parseHTML: (el) => clampColumnCount(el.getAttribute('data-columns')),
        renderHTML: (attrs) => ({
          'data-columns': String(clampColumnCount(attrs.columns)),
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="columnList"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'columnList',
        class: 'mote-column-list',
      }),
      0,
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(ColumnListNodeView);
  },
});

export function createColumnExtensions() {
  return [ColumnList, Column];
}
