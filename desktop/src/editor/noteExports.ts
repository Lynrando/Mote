import type { MoteApiClient } from '../api/client';

export type NoteExportKind = 'copy-md' | 'md' | 'html' | 'pdf';

export async function runNoteExport(
  kind: NoteExportKind,
  {
    noteId,
    title,
    isDark,
    api,
    flushIfDirty,
    pushToast,
  }: {
    noteId: string;
    title: string;
    isDark: boolean;
    api: MoteApiClient;
    flushIfDirty: () => Promise<void>;
    pushToast: (toast: { kind: 'success' | 'error'; message: string }) => void;
  },
): Promise<void> {
  const safeName = (title || 'note').replace(/[/\\:*?"<>|]/g, '_');
  const theme = isDark ? 'dark' : 'light';

  try {
    await flushIfDirty();
    if (kind === 'copy-md') {
      const md = await api.exportNoteMarkdown(noteId);
      await navigator.clipboard.writeText(md);
      pushToast({ kind: 'success', message: 'Markdown copied' });
      return;
    }
    if (kind === 'md') {
      const md = await api.exportNoteMarkdown(noteId);
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export Markdown',
          defaultPath: `${safeName}.md`,
          content: md,
          filters: [{ name: 'Markdown', extensions: ['md'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported Markdown' });
      }
      return;
    }
    if (kind === 'html') {
      const html = await api.exportNoteHtml(noteId, theme);
      if (window.moteDesktop) {
        const saved = await window.moteDesktop.saveFile({
          title: 'Export HTML',
          defaultPath: `${safeName}.html`,
          content: html,
          filters: [{ name: 'HTML Document', extensions: ['html'] }],
        });
        if (saved) pushToast({ kind: 'success', message: 'Exported HTML' });
      }
      return;
    }
    if (window.moteDesktop) {
      const bytes = await api.exportNotePdf(noteId, theme);
      const saved = await window.moteDesktop.saveFile({
        title: 'Export PDF',
        defaultPath: `${safeName}.pdf`,
        content: bytes,
        filters: [{ name: 'PDF Document', extensions: ['pdf'] }],
      });
      if (saved) pushToast({ kind: 'success', message: 'Exported PDF' });
    } else {
      window.print();
    }
  } catch (err) {
    const label =
      kind === 'copy-md' ? 'Copy' : kind === 'html' ? 'Export HTML' : kind === 'pdf' ? 'PDF export' : 'Export';
    pushToast({ kind: 'error', message: `${label} failed: ${err instanceof Error ? err.message : String(err)}` });
  }
}
