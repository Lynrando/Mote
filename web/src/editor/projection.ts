import type { Node as PMNode } from '@tiptap/pm/model';
import type { EditorProjectionUpdate } from './types';

const SHA256_RE = /^[0-9a-f]{64}$/i;

export function normalizeSha256(value: unknown): string {
  if (typeof value !== 'string') return '';
  const trimmed = value.trim();
  return SHA256_RE.test(trimmed) ? trimmed.toLowerCase() : '';
}

function extractInlineText(node: PMNode): string {
  return node.textBetween(0, node.content.size, '\n', (leafNode) => {
    if (leafNode.type.name === 'inlineMath') {
      return typeof leafNode.attrs.latex === 'string' ? leafNode.attrs.latex.trim() : '';
    }
    if (leafNode.type.name === 'noteLink') {
      const label = typeof leafNode.attrs.label === 'string' ? leafNode.attrs.label.trim() : '';
      const heading =
        typeof leafNode.attrs.heading === 'string' ? leafNode.attrs.heading.trim() : '';
      if (!label) return '';
      return heading ? `${label}#${heading}` : label;
    }
    if (leafNode.type.name === 'hardBreak') {
      return '\n';
    }
    return '';
  });
}

function collectBlockText(node: PMNode, lines: string[]): void {
  const type = node.type.name;

  if (type === 'moteImage') {
    const caption = typeof node.attrs.caption === 'string' ? node.attrs.caption.trim() : '';
    if (caption) lines.push(caption);
    return;
  }

  if (type === 'moteAttachment') {
    const filename = typeof node.attrs.filename === 'string' ? node.attrs.filename.trim() : '';
    if (filename) lines.push(filename);
    return;
  }

  if (type === 'blockMath') {
    const latex = typeof node.attrs.latex === 'string' ? node.attrs.latex.trim() : '';
    if (latex) lines.push(latex);
    return;
  }

  if (type === 'horizontalRule' || type === 'moteWhiteboard') {
    return;
  }

  if (type === 'table') {
    node.forEach((row) => {
      const cells: string[] = [];
      row.forEach((cell) => {
        const text = extractInlineText(cell).replace(/\s+/g, ' ').trim();
        if (text) cells.push(text);
      });
      if (cells.length > 0) {
        lines.push(cells.join(' | '));
      }
    });
    return;
  }

  if (type === 'columnList' || type === 'column') {
    node.forEach((child) => {
      collectBlockText(child, lines);
    });
    return;
  }

  if (node.isTextblock) {
    const text = extractInlineText(node).trimEnd();
    if (text.trim().length > 0) {
      lines.push(text);
    }
    return;
  }

  node.forEach((child) => {
    collectBlockText(child, lines);
  });
}

/**
 * Extracts `plain_text`, `excerpt`, `cover_blob_hash` (first `moteImage`),
 * and deduplicated `blob_hashes` (`moteImage` + `moteAttachment`) from a ProseMirror document.
 * Recursively handles headings (H1-H4), toggleHeading/toggleBlock, columnList/column,
 * inlineMath/blockMath, codeBlock (including mermaid), callout, tables, lists, and media blocks.
 */
export function extractEditorProjection(doc: PMNode): EditorProjectionUpdate {
  const lines: string[] = [];
  let coverBlobHash = '';
  const blobHashSet = new Set<string>();

  doc.descendants((node) => {
    const type = node.type.name;
    if (type === 'moteImage') {
      const sha = normalizeSha256(node.attrs.sha256);
      if (sha) {
        if (!coverBlobHash) {
          coverBlobHash = sha;
        }
        blobHashSet.add(sha);
      }
      return false;
    }

    if (type === 'moteAttachment') {
      const sha = normalizeSha256(node.attrs.sha256);
      if (sha) {
        blobHashSet.add(sha);
      }
      return false;
    }

    return true;
  });

  collectBlockText(doc, lines);

  const plain_text = lines.join('\n').trim();
  const excerpt = plain_text
    .split(/\r?\n/)
    .map((line) => line.replace(/[ \t]+/g, ' ').trim())
    .filter((line) => line.length > 0)
    .join('\n')
    .slice(0, 200);

  return {
    plain_text,
    excerpt,
    cover_blob_hash: coverBlobHash,
    blob_hashes: Array.from(blobHashSet),
  };
}
