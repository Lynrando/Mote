import { Extension, type Editor } from '@tiptap/react';
import { Plugin, PluginKey } from '@tiptap/pm/state';
import { Decoration, DecorationSet } from '@tiptap/pm/view';
import {
  cacheBlobPreviewUrl,
  createTransientObjectUrl,
  readImageDimensions,
  revokeTransientObjectUrl,
} from '../blobCache';
import { normalizeSha256 } from '../projection';
import type { NoteEditorProps } from '../types';
import { getImeGuardStorage, isEditorComposing } from './imeGuard';

export interface MediaPasteDropOptions {
  getOnUploadBlob: () => NoteEditorProps['onUploadBlob'];
  getOnNotice: () => ((message: string) => void) | undefined;
}

interface UploadPlaceholderAction {
  add?: { id: string; pos: number; previewUrl: string; filename: string; isImage: boolean };
  remove?: { id: string };
}

export const MediaUploadPluginKey = new PluginKey<DecorationSet>('moteMediaUpload');

let uploadSeq = 0;

function createPlaceholderWidget(previewUrl: string, filename: string, isImage: boolean): HTMLElement {
  const wrap = document.createElement('div');
  wrap.className = 'mote-upload-placeholder';
  wrap.contentEditable = 'false';

  if (isImage && previewUrl) {
    const img = document.createElement('img');
    img.src = previewUrl;
    img.alt = filename;
    img.className = 'mote-upload-placeholder-img';
    wrap.appendChild(img);
  }

  const badge = document.createElement('div');
  badge.className = 'mote-upload-placeholder-badge';
  badge.textContent = isImage ? '正在保存到本地…' : `正在保存 ${filename}…`;
  wrap.appendChild(badge);

  return wrap;
}

function findPlaceholderPos(editor: Editor, id: string): number | null {
  const decos = MediaUploadPluginKey.getState(editor.state);
  if (!decos) return null;
  const found = decos.find(undefined, undefined, (spec) => spec.id === id);
  return found.length > 0 ? found[0]!.from : null;
}

export async function uploadAndInsertFiles(
  editor: Editor,
  files: File[],
  options: MediaPasteDropOptions,
  explicitPos?: number,
): Promise<void> {
  if (!editor.isEditable || editor.isDestroyed || files.length === 0) return;
  const onUploadBlob = options.getOnUploadBlob();
  if (!onUploadBlob) {
    options.getOnNotice()?.('当前未配置文件存储处理器');
    return;
  }

  for (const file of files) {
    const isImage = file.type.startsWith('image/');
    const id = `upload-${++uploadSeq}`;
    const transientPreviewUrl = isImage ? createTransientObjectUrl(file) : '';
    const insertAt = Math.max(
      0,
      Math.min(explicitPos ?? editor.state.selection.from, editor.state.doc.content.size),
    );

    // 0ms local visual preview via ProseMirror decoration (never pollutes Yjs)
    editor.view.dispatch(
      editor.state.tr.setMeta(MediaUploadPluginKey, {
        add: {
          id,
          pos: insertAt,
          previewUrl: transientPreviewUrl,
          filename: file.name || 'file',
          isImage,
        },
      } satisfies UploadPlaceholderAction),
    );

    try {
      const uploaded = await onUploadBlob(file);
      const needsMeasure =
        isImage && (uploaded.width == null || uploaded.height == null);
      const measured = needsMeasure
        ? await readImageDimensions(file, uploaded.objectUrl || transientPreviewUrl)
        : null;

      if (editor.isDestroyed) {
        if (transientPreviewUrl) revokeTransientObjectUrl(transientPreviewUrl);
        return;
      }

      const sha256 = normalizeSha256(uploaded.sha256);
      const cachedUrl = uploaded.objectUrl || transientPreviewUrl;
      if (sha256 && cachedUrl) {
        cacheBlobPreviewUrl(sha256, cachedUrl, 'local');
      }
      // Only revoke our transient URL if the blob store returned a different URL
      if (transientPreviewUrl && uploaded.objectUrl && uploaded.objectUrl !== transientPreviewUrl) {
        revokeTransientObjectUrl(transientPreviewUrl);
      }

      const targetPos = findPlaceholderPos(editor, id) ?? editor.state.selection.from;
      const removeTr = editor.state.tr.setMeta(MediaUploadPluginKey, {
        remove: { id },
      } satisfies UploadPlaceholderAction);
      editor.view.dispatch(removeTr);

      if (!sha256) {
        options.getOnNotice()?.('文件校验失败，未插入');
        continue;
      }

      const clampedPos = Math.max(0, Math.min(targetPos, editor.state.doc.content.size));
      if (isImage) {
        const width = uploaded.width ?? measured?.width ?? null;
        const height = uploaded.height ?? measured?.height ?? null;
        editor
          .chain()
          .focus()
          .insertContentAt(clampedPos, {
            type: 'moteImage',
            attrs: {
              sha256,
              width,
              height,
              caption: '',
            },
          })
          .run();
      } else {
        editor
          .chain()
          .focus()
          .insertContentAt(clampedPos, {
            type: 'moteAttachment',
            attrs: {
              sha256,
              filename: file.name || 'attachment',
              sizeBytes: uploaded.sizeBytes || file.size || 0,
              mimeType: uploaded.mimeType || file.type || 'application/octet-stream',
            },
          })
          .run();
      }
    } catch {
      if (transientPreviewUrl) revokeTransientObjectUrl(transientPreviewUrl);
      if (!editor.isDestroyed) {
        editor.view.dispatch(
          editor.state.tr.setMeta(MediaUploadPluginKey, {
            remove: { id },
          } satisfies UploadPlaceholderAction),
        );
        options.getOnNotice()?.(`保存 ${file.name || '文件'} 失败`);
      }
    }
  }
}

export const MediaPasteDrop = Extension.create<MediaPasteDropOptions>({
  name: 'moteMediaPasteDrop',
  priority: 200,

  addOptions() {
    return {
      getOnUploadBlob: () => undefined,
      getOnNotice: () => undefined,
    };
  },

  addProseMirrorPlugins() {
    const editor = this.editor;
    const options = this.options;

    return [
      new Plugin<DecorationSet>({
        key: MediaUploadPluginKey,
        state: {
          init() {
            return DecorationSet.empty;
          },
          apply(tr, set) {
            let nextSet = set.map(tr.mapping, tr.doc);
            const action = tr.getMeta(MediaUploadPluginKey) as UploadPlaceholderAction | undefined;
            if (action?.add) {
              const { id, pos, previewUrl, filename, isImage } = action.add;
              const widget = Decoration.widget(
                Math.max(0, Math.min(pos, tr.doc.content.size)),
                () => createPlaceholderWidget(previewUrl, filename, isImage),
                { id },
              );
              nextSet = nextSet.add(tr.doc, [widget]);
            }
            if (action?.remove) {
              const toRemove = nextSet.find(
                undefined,
                undefined,
                (spec) => spec.id === action.remove!.id,
              );
              nextSet = nextSet.remove(toRemove);
            }
            return nextSet;
          },
        },
        props: {
          decorations(state) {
            return MediaUploadPluginKey.getState(state);
          },
          handlePaste(_view, event) {
            if (!editor.isEditable || isEditorComposing(editor)) return false;
            const items = event.clipboardData?.files;
            if (!items || items.length === 0) return false;
            const files = Array.from(items);
            event.preventDefault();
            void uploadAndInsertFiles(editor, files, options);
            return true;
          },
          handleDrop(view, event, _slice, moved) {
            // CRITICAL: never intercept internal ProseMirror / DragHandle block reorders (#8585)
            if (moved || view.dragging || getImeGuardStorage(editor)?.isInternalDragging) {
              return false;
            }
            if (!editor.isEditable || isEditorComposing(editor)) return false;
            const files = event.dataTransfer?.files;
            if (!files || files.length === 0) return false;
            event.preventDefault();
            const coords = view.posAtCoords({ left: event.clientX, top: event.clientY });
            void uploadAndInsertFiles(editor, Array.from(files), options, coords?.pos);
            return true;
          },
        },
      }),
    ];
  },
});
