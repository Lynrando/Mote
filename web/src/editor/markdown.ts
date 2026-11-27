import type { Editor, JSONContent } from '@tiptap/react';
import type { Node as PMNode } from '@tiptap/pm/model';
import { normalizeSha256 } from './projection';

type MarkdownInput = Editor | PMNode | JSONContent;

interface MarkJSON {
  type: string;
  attrs?: Record<string, unknown>;
}

function isEditor(input: MarkdownInput): input is Editor {
  return typeof (input as Editor).getJSON === 'function' && 'state' in input;
}

function isPMNode(input: MarkdownInput): input is PMNode {
  return (
    typeof (input as PMNode).toJSON === 'function' &&
    'type' in input &&
    typeof (input as PMNode).type === 'object'
  );
}

function toJSONContent(input: MarkdownInput): JSONContent {
  if (isEditor(input)) {
    return input.getJSON();
  }
  if (isPMNode(input)) {
    return input.toJSON() as JSONContent;
  }
  return input;
}

function wrapInlineCode(text: string): string {
  const runs = text.match(/`+/g);
  const maxLen = runs ? Math.max(...runs.map((r) => r.length)) : 0;
  const fence = '`'.repeat(maxLen + 1);
  const needsPadding =
    text.startsWith('`') ||
    text.endsWith('`') ||
    (text.startsWith(' ') && text.endsWith(' ') && text.trim().length > 0);
  return needsPadding ? `${fence} ${text} ${fence}` : `${fence}${text}${fence}`;
}

function applyMarks(rawText: string, marks: MarkJSON[] | undefined): string {
  if (!marks || marks.length === 0) return rawText;

  // Preserve leading/trailing whitespace outside emphasis delimiters so Markdown stays valid.
  const hasCode = marks.some((m) => m.type === 'code');
  let out = rawText;

  // Apply code first so other marks wrap cleanly around it if combined.
  if (hasCode) {
    out = wrapInlineCode(out);
  }

  for (const mark of marks) {
    switch (mark.type) {
      case 'code':
      case 'textStyle':
        break;
      case 'bold':
        out = wrapKeepingEdgeSpaces(out, '**');
        break;
      case 'italic':
        out = wrapKeepingEdgeSpaces(out, '*');
        break;
      case 'strike':
        out = wrapKeepingEdgeSpaces(out, '~~');
        break;
      case 'underline':
        out = `<u>${out}</u>`;
        break;
      case 'highlight':
        out = wrapKeepingEdgeSpaces(out, '==');
        break;
      case 'link': {
        const href = typeof mark.attrs?.href === 'string' ? mark.attrs.href : '';
        if (href) {
          out = `[${out}](${href})`;
        }
        break;
      }
      default:
        break;
    }
  }

  return out;
}

function wrapKeepingEdgeSpaces(text: string, marker: string): string {
  const match = text.match(/^(\s*)([\s\S]*?)(\s*)$/);
  if (!match || !match[2]) return text;
  return `${match[1]}${marker}${match[2]}${marker}${match[3]}`;
}

function serializeInline(nodes: JSONContent[] | undefined): string {
  if (!nodes || nodes.length === 0) return '';
  let out = '';
  for (const node of nodes) {
    if (node.type === 'text') {
      out += applyMarks(node.text ?? '', node.marks as MarkJSON[] | undefined);
    } else if (node.type === 'inlineMath') {
      const latex = typeof node.attrs?.latex === 'string' ? node.attrs.latex.trim() : '';
      if (latex) {
        out += `$${latex}$`;
      }
    } else if (node.type === 'noteLink') {
      const label = typeof node.attrs?.label === 'string' ? node.attrs.label.trim() : '';
      const heading = typeof node.attrs?.heading === 'string' ? node.attrs.heading.trim() : '';
      if (label) {
        out += heading ? `[[${label}#${heading}]]` : `[[${label}]]`;
      }
    } else if (node.type === 'hardBreak') {
      out += '  \n';
    } else if (node.content) {
      out += serializeInline(node.content);
    }
  }
  return out;
}

function escapeTableCell(text: string): string {
  return text.replace(/\|/g, '\\|').replace(/\r?\n+/g, '<br>');
}

function serializeTable(node: JSONContent): string {
  const rows = node.content ?? [];
  if (rows.length === 0) return '';

  const matrix: string[][] = [];
  let maxCols = 0;

  for (const row of rows) {
    const cells: string[] = [];
    for (const cell of row.content ?? []) {
      const cellText = (cell.content ?? [])
        .map((child) => serializeInline(child.content))
        .join(' ')
        .trim();
      cells.push(escapeTableCell(cellText));
    }
    if (cells.length > maxCols) maxCols = cells.length;
    matrix.push(cells);
  }

  if (maxCols === 0) return '';

  const normalized = matrix.map((row) => {
    const padded = [...row];
    while (padded.length < maxCols) padded.push('');
    return padded;
  });

  const header = normalized[0]!;
  const separator = Array.from({ length: maxCols }, () => '---');
  const lines = [
    `| ${header.join(' | ')} |`,
    `| ${separator.join(' | ')} |`,
    ...normalized.slice(1).map((r) => `| ${r.join(' | ')} |`),
  ];

  return lines.join('\n');
}

function serializeListItem(
  item: JSONContent,
  prefix: string,
  indent: string,
): string {
  const children = item.content ?? [];
  if (children.length === 0) return `${indent}${prefix}`;

  const parts: string[] = [];
  const childIndent = `${indent}  `;

  children.forEach((child, idx) => {
    if (idx === 0 && child.type === 'paragraph') {
      parts.push(`${indent}${prefix}${serializeInline(child.content)}`);
    } else if (
      child.type === 'bulletList' ||
      child.type === 'orderedList' ||
      child.type === 'taskList'
    ) {
      parts.push(serializeList(child, childIndent));
    } else {
      const rendered = serializeBlock(child, childIndent);
      if (rendered) {
        if (idx === 0) {
          parts.push(`${indent}${prefix}${rendered.trimStart()}`);
        } else {
          parts.push(
            rendered
              .split('\n')
              .map((line) => (line ? `${childIndent}${line}` : ''))
              .join('\n'),
          );
        }
      }
    }
  });

  return parts.join('\n');
}

function serializeList(node: JSONContent, indent: string): string {
  const items = node.content ?? [];
  const lines: string[] = [];

  if (node.type === 'bulletList') {
    for (const item of items) {
      lines.push(serializeListItem(item, '- ', indent));
    }
  } else if (node.type === 'orderedList') {
    const start = typeof node.attrs?.start === 'number' ? node.attrs.start : 1;
    items.forEach((item, idx) => {
      lines.push(serializeListItem(item, `${start + idx}. `, indent));
    });
  } else if (node.type === 'taskList') {
    for (const item of items) {
      const checked = item.attrs?.checked === true || item.attrs?.checked === 'true';
      lines.push(serializeListItem(item, `- [${checked ? 'x' : ' '}] `, indent));
    }
  }

  return lines.join('\n');
}

const CALLOUT_GFM_TAG: Record<string, string> = {
  info: 'NOTE',
  tip: 'TIP',
  warn: 'WARNING',
  note: 'NOTE',
};

function serializeToggle(node: JSONContent, headingLevel: number | null): string {
  const children = node.content ?? [];
  const summaryNode = children.find((c) => c.type === 'toggleHeadingSummary');
  const contentNode = children.find((c) => c.type === 'toggleHeadingContent');
  const summaryText = serializeInline(summaryNode?.content).trim();
  const summaryLabel =
    headingLevel !== null
      ? `${'#'.repeat(headingLevel)}${summaryText ? ` ${summaryText}` : ''}`
      : summaryText;
  const body = serializeBlocks(contentNode?.content ?? []);
  const openAttr = node.attrs?.open === true ? ' open' : '';

  if (!body) {
    return `<details${openAttr}>\n<summary>${summaryLabel}</summary>\n</details>`;
  }
  return `<details${openAttr}>\n<summary>${summaryLabel}</summary>\n\n${body}\n\n</details>`;
}

function serializeBlock(node: JSONContent, indent: string = ''): string {
  switch (node.type) {
    case 'paragraph':
      return serializeInline(node.content);

    case 'heading': {
      const level = Math.max(1, Math.min(6, Number(node.attrs?.level ?? 1)));
      return `${'#'.repeat(level)} ${serializeInline(node.content)}`;
    }

    case 'toggleHeading': {
      const level = Math.max(1, Math.min(4, Number(node.attrs?.level ?? 2)));
      return serializeToggle(node, level);
    }

    case 'toggleBlock':
      return serializeToggle(node, null);

    case 'blockMath': {
      const latex = typeof node.attrs?.latex === 'string' ? node.attrs.latex.trim() : '';
      if (!latex) return '';
      return `$$\n${latex}\n$$`;
    }

    case 'bulletList':
    case 'orderedList':
    case 'taskList':
      return serializeList(node, indent);

    case 'blockquote': {
      const inner = serializeBlocks(node.content ?? []);
      return inner
        .split('\n')
        .map((line) => (line.length > 0 ? `> ${line}` : '>'))
        .join('\n');
    }

    case 'callout': {
      const variant = typeof node.attrs?.variant === 'string' ? node.attrs.variant : 'info';
      const emoji = typeof node.attrs?.emoji === 'string' ? node.attrs.emoji : '';
      const gfmTag = CALLOUT_GFM_TAG[variant] ?? 'NOTE';
      const header = emoji ? `> [!${gfmTag}] ${emoji}` : `> [!${gfmTag}]`;
      const inner = serializeBlocks(node.content ?? []);
      const bodyLines = inner
        ? inner.split('\n').map((line) => (line.length > 0 ? `> ${line}` : '>'))
        : [];
      return [header, ...bodyLines].join('\n');
    }

    case 'codeBlock': {
      const lang =
        typeof node.attrs?.language === 'string' && node.attrs.language !== 'plaintext'
          ? node.attrs.language
          : '';
      const rawCode = (node.content ?? []).map((c) => c.text ?? '').join('');
      const backtickRuns = rawCode.match(/`{3,}/g);
      const maxTicks = backtickRuns ? Math.max(...backtickRuns.map((r) => r.length)) : 2;
      const fence = '`'.repeat(Math.max(3, maxTicks + 1));
      return `${fence}${lang}\n${rawCode}\n${fence}`;
    }

    case 'columnList': {
      const colBlocks: string[] = [];
      for (const col of node.content ?? []) {
        const rendered = serializeBlocks(col.content ?? []);
        if (rendered) {
          colBlocks.push(rendered);
        }
      }
      return colBlocks.join('\n\n');
    }

    case 'column':
      return serializeBlocks(node.content ?? []);

    case 'table':
      return serializeTable(node);

    case 'horizontalRule':
      return '---';

    case 'moteImage': {
      const sha = normalizeSha256(node.attrs?.sha256);
      const caption = typeof node.attrs?.caption === 'string' ? node.attrs.caption : '';
      const alt = caption.replace(/[\[\]]/g, '\\$&');
      const target = sha ? `assets/${sha}` : '';
      return target ? `![${alt}](${target})` : '';
    }

    case 'moteAttachment': {
      const sha = normalizeSha256(node.attrs?.sha256);
      const filename =
        typeof node.attrs?.filename === 'string' && node.attrs.filename
          ? node.attrs.filename
          : sha || 'attachment';
      const safeLabel = filename.replace(/[\[\]]/g, '\\$&');
      const target = sha ? `assets/${sha}` : '';
      return target ? `[${safeLabel}](${target})` : safeLabel;
    }

    case 'moteWhiteboard': {
      const title = typeof node.attrs?.title === 'string' ? node.attrs.title.trim() : '';
      const wbId = typeof node.attrs?.whiteboardId === 'string' ? node.attrs.whiteboardId.trim() : '';
      const label = title || wbId || '白板';
      return `> [白板: ${label}]`;
    }

    default: {
      if (node.content) {
        return serializeBlocks(node.content);
      }
      return '';
    }
  }
}

function serializeBlocks(nodes: JSONContent[]): string {
  const blocks: string[] = [];
  for (const node of nodes) {
    const rendered = serializeBlock(node);
    // Keep non-empty blocks; skip completely empty trailing placeholder paragraphs
    if (rendered.length > 0) {
      blocks.push(rendered);
    }
  }
  return blocks.join('\n\n').trim();
}

/**
 * Converts a Tiptap Editor, ProseMirror Node, or Tiptap JSONContent document
 * into clean GitHub-Flavored Markdown (used by `⌘⇧C` copy-as-Markdown and external callers).
 */
export function docToMarkdown(input: MarkdownInput): string {
  const json = toJSONContent(input);
  if (json.type === 'doc') {
    return serializeBlocks(json.content ?? []);
  }
  return serializeBlock(json).trim();
}
