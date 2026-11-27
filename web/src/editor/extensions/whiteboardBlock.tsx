import { createContext, useContext, useState } from 'react';
import {
  Node,
  NodeViewWrapper,
  ReactNodeViewRenderer,
  mergeAttributes,
  type Editor,
  type ReactNodeViewProps,
} from '@tiptap/react';
import { ArrowUpDown, Download, Maximize2, PenTool, Trash2 } from 'lucide-react';
import { svgToDataUrl } from '../../whiteboard/export';
import type { EmbeddedWhiteboardPreview, NoteEditorProps } from '../types';

export interface WhiteboardBlockRuntimeValue {
  whiteboardsById?: Map<string, EmbeddedWhiteboardPreview>;
  onOpenWhiteboardModal?: NoteEditorProps['onOpenWhiteboardModal'];
  onExportWhiteboardSvg?: NoteEditorProps['onExportWhiteboardSvg'];
}

export const WhiteboardBlockRuntimeContext = createContext<WhiteboardBlockRuntimeValue>({});

export const DEFAULT_WHITEBOARD_BLOCK_HEIGHT = 360;
export const MIN_WHITEBOARD_BLOCK_HEIGHT = 220;
export const MAX_WHITEBOARD_BLOCK_HEIGHT = 720;
const HEIGHT_PRESETS = [260, 360, 520] as const;

export function clampWhiteboardBlockHeight(raw: unknown): number {
  const num = typeof raw === 'number' ? raw : Number(raw);
  if (!Number.isFinite(num) || num <= 0) return DEFAULT_WHITEBOARD_BLOCK_HEIGHT;
  return Math.max(
    MIN_WHITEBOARD_BLOCK_HEIGHT,
    Math.min(MAX_WHITEBOARD_BLOCK_HEIGHT, Math.round(num)),
  );
}

export function insertWhiteboardBlock(
  editor: Editor,
  attrs: { whiteboardId: string; title?: string; height?: number },
  targetPos?: number,
): boolean {
  if (editor.isDestroyed || !editor.isEditable) return false;
  const nodeContent = {
    type: 'moteWhiteboard',
    attrs: {
      whiteboardId: attrs.whiteboardId,
      title: attrs.title?.trim() || '未命名白板',
      height: clampWhiteboardBlockHeight(attrs.height),
    },
  };

  if (typeof targetPos === 'number') {
    const clampedPos = Math.max(0, Math.min(targetPos, editor.state.doc.content.size));
    const $pos = editor.state.doc.resolve(clampedPos);
    const isEmptyPara =
      $pos.depth >= 1 &&
      $pos.parent.type.name === 'paragraph' &&
      $pos.parent.content.size === 0;
    if (isEmptyPara) {
      return editor
        .chain()
        .focus()
        .insertContentAt({ from: $pos.before($pos.depth), to: $pos.after($pos.depth) }, nodeContent)
        .run();
    }
    return editor.chain().focus().insertContentAt(clampedPos, nodeContent).run();
  }

  return editor.chain().focus().insertContent(nodeContent).run();
}

function MoteWhiteboardNodeView({
  node,
  selected,
  updateAttributes,
  deleteNode,
  editor,
}: ReactNodeViewProps) {
  const runtime = useContext(WhiteboardBlockRuntimeContext);
  const whiteboardId = typeof node.attrs.whiteboardId === 'string' ? node.attrs.whiteboardId : '';
  const storedTitle = typeof node.attrs.title === 'string' ? node.attrs.title : '未命名白板';
  const storedHeight = clampWhiteboardBlockHeight(node.attrs.height);

  const [dragHeight, setDragHeight] = useState<number | null>(null);
  const preview = whiteboardId ? runtime.whiteboardsById?.get(whiteboardId) : undefined;
  const displayTitle = preview?.title?.trim() || storedTitle || '未命名白板';
  const elementCount = preview?.elementCount ?? 0;
  const thumbnailUrl = preview?.thumbnailSvg ? svgToDataUrl(preview.thumbnailSvg) : '';
  const effectiveHeight = dragHeight ?? storedHeight;

  const handleOpenEditor = () => {
    if (!whiteboardId) return;
    runtime.onOpenWhiteboardModal?.(whiteboardId, {
      title: displayTitle,
      onTitleChange: (nextTitle: string) => {
        if (editor.isEditable) {
          updateAttributes({ title: nextTitle || '未命名白板' });
        }
      },
    });
  };

  const handleCycleHeight = () => {
    if (!editor.isEditable) return;
    const next =
      HEIGHT_PRESETS.find((h) => h > storedHeight + 20) ?? HEIGHT_PRESETS[0];
    updateAttributes({ height: next });
  };

  const handleStartHeightResize = (e: React.MouseEvent) => {
    if (!editor.isEditable) return;
    e.preventDefault();
    e.stopPropagation();
    const startY = e.clientY;
    const startH = storedHeight;
    let latestH = startH;

    const onMove = (ev: MouseEvent) => {
      latestH = clampWhiteboardBlockHeight(startH + (ev.clientY - startY));
      setDragHeight(latestH);
    };
    const onUp = () => {
      document.removeEventListener('mousemove', onMove);
      document.removeEventListener('mouseup', onUp);
      setDragHeight(null);
      updateAttributes({ height: latestH });
    };
    document.addEventListener('mousemove', onMove);
    document.addEventListener('mouseup', onUp);
  };

  return (
    <NodeViewWrapper
      className={`mote-wb-block ${selected ? 'is-selected' : ''}`}
      data-type="mote-whiteboard"
      data-whiteboard-id={whiteboardId}
      data-testid={`embedded-whiteboard-${whiteboardId || 'empty'}`}
      contentEditable={false}
    >
      <div className="mote-wb-card" style={{ height: `${effectiveHeight}px` }}>
        {/* Hover Micro-Toolbar */}
        <div className="mote-wb-toolbar" onMouseDown={(e) => e.preventDefault()}>
          <div className="mote-wb-toolbar-left">
            <PenTool size={13} strokeWidth={1.8} className="mote-wb-toolbar-icon" />
            <span className="mote-wb-toolbar-title">{displayTitle}</span>
            {elementCount > 0 && (
              <span className="mote-wb-toolbar-badge">{elementCount} 个元素</span>
            )}
          </div>
          <div className="mote-wb-toolbar-actions">
            <button
              type="button"
              className="mote-wb-action-btn is-primary"
              data-testid="wb-block-edit-btn"
              onClick={handleOpenEditor}
            >
              <Maximize2 size={12} />
              <span>编辑画板</span>
            </button>
            <button
              type="button"
              className="mote-wb-action-btn"
              title="导出 SVG"
              aria-label="导出白板 SVG"
              data-testid="wb-block-export-btn"
              onClick={() => whiteboardId && runtime.onExportWhiteboardSvg?.(whiteboardId, displayTitle)}
            >
              <Download size={12} />
              <span>导出 SVG</span>
            </button>
            {editor.isEditable && (
              <>
                <button
                  type="button"
                  className="mote-wb-action-btn"
                  title="切换画板高度"
                  aria-label="调整高度"
                  data-testid="wb-block-height-btn"
                  onClick={handleCycleHeight}
                >
                  <ArrowUpDown size={12} />
                  <span>调整高度</span>
                </button>
                <button
                  type="button"
                  className="mote-wb-action-btn is-danger"
                  title="移除白板块"
                  aria-label="移除白板块"
                  data-testid="wb-block-remove-btn"
                  onClick={() => deleteNode()}
                >
                  <Trash2 size={12} />
                  <span>移除</span>
                </button>
              </>
            )}
          </div>
        </div>

        {/* Interactive Dot-Grid Preview Canvas */}
        <button
          type="button"
          className="mote-wb-preview-surface"
          onClick={handleOpenEditor}
          aria-label={`编辑白板 ${displayTitle}`}
        >
          {thumbnailUrl ? (
            <img
              src={thumbnailUrl}
              alt={`${displayTitle} 预览`}
              draggable={false}
              className="mote-wb-preview-img"
            />
          ) : (
            <div className="mote-wb-empty-state">
              <div className="mote-wb-empty-icon">
                <PenTool size={18} strokeWidth={1.65} />
              </div>
              <span className="mote-wb-empty-title">点击开始绘制白板</span>
              <span className="mote-wb-empty-sub">支持图形、压感画笔、智能连线、便签与 Mote 笔记卡片</span>
            </div>
          )}
        </button>

        {/* Bottom height resize bar */}
        {editor.isEditable && (
          <div
            role="separator"
            aria-orientation="horizontal"
            aria-label="拖拽调整白板高度"
            className="mote-wb-resize-bar"
            onMouseDown={handleStartHeightResize}
          >
            <span className="mote-wb-resize-pill" />
          </div>
        )}
      </div>
    </NodeViewWrapper>
  );
}

export const MoteWhiteboard = Node.create({
  name: 'moteWhiteboard',
  group: 'block',
  atom: true,
  draggable: true,
  selectable: true,

  addAttributes() {
    return {
      whiteboardId: {
        default: '',
        parseHTML: (el) => el.getAttribute('data-whiteboard-id') ?? '',
        renderHTML: (attrs) =>
          typeof attrs.whiteboardId === 'string' && attrs.whiteboardId
            ? { 'data-whiteboard-id': attrs.whiteboardId }
            : {},
      },
      title: {
        default: '未命名白板',
        parseHTML: (el) => el.getAttribute('data-title') ?? '未命名白板',
        renderHTML: (attrs) =>
          typeof attrs.title === 'string' && attrs.title
            ? { 'data-title': attrs.title }
            : {},
      },
      height: {
        default: DEFAULT_WHITEBOARD_BLOCK_HEIGHT,
        parseHTML: (el) => clampWhiteboardBlockHeight(el.getAttribute('data-height')),
        renderHTML: (attrs) => ({
          'data-height': String(clampWhiteboardBlockHeight(attrs.height)),
        }),
      },
    };
  },

  parseHTML() {
    return [{ tag: 'div[data-type="mote-whiteboard"]' }];
  },

  renderHTML({ HTMLAttributes }) {
    return [
      'div',
      mergeAttributes(HTMLAttributes, {
        'data-type': 'mote-whiteboard',
        class: 'mote-wb-block',
      }),
    ];
  },

  addNodeView() {
    return ReactNodeViewRenderer(MoteWhiteboardNodeView);
  },
});
