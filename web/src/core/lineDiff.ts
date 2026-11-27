export type DiffLineKind = 'context' | 'added' | 'removed';

export interface DiffLine {
  kind: DiffLineKind;
  text: string;
  oldLine: number | null;
  newLine: number | null;
}

export interface DiffSummary {
  added: number;
  removed: number;
  unchanged: number;
}

function splitLines(raw: string): string[] {
  if (!raw) return [];
  return raw.replace(/\r\n/g, '\n').replace(/\r/g, '\n').split('\n');
}

const MAX_LCS_CELLS = 250_000;

/**
 * Computes a clean line-level diff between `oldText` and `newText` using
 * common prefix/suffix trimming + exact LCS dynamic programming (with a safe
 * linear fallback for very large files so the UI never blocks).
 */
export function computeLineDiff(oldText: string, newText: string): DiffLine[] {
  const oldLines = splitLines(oldText);
  const newLines = splitLines(newText);

  if (oldLines.length === 0 && newLines.length === 0) {
    return [];
  }

  // Trim matching prefix
  let prefix = 0;
  const minLen = Math.min(oldLines.length, newLines.length);
  while (prefix < minLen && oldLines[prefix] === newLines[prefix]) {
    prefix += 1;
  }

  // Trim matching suffix (disjoint from prefix)
  let suffix = 0;
  while (
    suffix < oldLines.length - prefix &&
    suffix < newLines.length - prefix &&
    oldLines[oldLines.length - 1 - suffix] === newLines[newLines.length - 1 - suffix]
  ) {
    suffix += 1;
  }

  const out: DiffLine[] = [];

  for (let i = 0; i < prefix; i += 1) {
    out.push({
      kind: 'context',
      text: oldLines[i]!,
      oldLine: i + 1,
      newLine: i + 1,
    });
  }

  const midOld = oldLines.slice(prefix, oldLines.length - suffix);
  const midNew = newLines.slice(prefix, newLines.length - suffix);
  const m = midOld.length;
  const n = midNew.length;

  if (m === 0 && n > 0) {
    for (let j = 0; j < n; j += 1) {
      out.push({
        kind: 'added',
        text: midNew[j]!,
        oldLine: null,
        newLine: prefix + j + 1,
      });
    }
  } else if (n === 0 && m > 0) {
    for (let i = 0; i < m; i += 1) {
      out.push({
        kind: 'removed',
        text: midOld[i]!,
        oldLine: prefix + i + 1,
        newLine: null,
      });
    }
  } else if (m > 0 && n > 0) {
    if (m * n <= MAX_LCS_CELLS) {
      // Exact LCS DP table (bottom-up so ties naturally align cleanly)
      const cols = n + 1;
      const dp = new Int32Array((m + 1) * cols);

      for (let i = m - 1; i >= 0; i -= 1) {
        const rowOffset = i * cols;
        const nextRowOffset = (i + 1) * cols;
        for (let j = n - 1; j >= 0; j -= 1) {
          if (midOld[i] === midNew[j]) {
            dp[rowOffset + j] = dp[nextRowOffset + (j + 1)]! + 1;
          } else {
            const down = dp[nextRowOffset + j]!;
            const right = dp[rowOffset + (j + 1)]!;
            dp[rowOffset + j] = down >= right ? down : right;
          }
        }
      }

      let i = 0;
      let j = 0;
      while (i < m && j < n) {
        if (midOld[i] === midNew[j]) {
          out.push({
            kind: 'context',
            text: midOld[i]!,
            oldLine: prefix + i + 1,
            newLine: prefix + j + 1,
          });
          i += 1;
          j += 1;
        } else if (dp[(i + 1) * cols + j]! >= dp[i * cols + (j + 1)]!) {
          out.push({
            kind: 'removed',
            text: midOld[i]!,
            oldLine: prefix + i + 1,
            newLine: null,
          });
          i += 1;
        } else {
          out.push({
            kind: 'added',
            text: midNew[j]!,
            oldLine: null,
            newLine: prefix + j + 1,
          });
          j += 1;
        }
      }

      while (i < m) {
        out.push({
          kind: 'removed',
          text: midOld[i]!,
          oldLine: prefix + i + 1,
          newLine: null,
        });
        i += 1;
      }
      while (j < n) {
        out.push({
          kind: 'added',
          text: midNew[j]!,
          oldLine: null,
          newLine: prefix + j + 1,
        });
        j += 1;
      }
    } else {
      // Bounded fallback for gigantic documents
      for (let i = 0; i < m; i += 1) {
        out.push({
          kind: 'removed',
          text: midOld[i]!,
          oldLine: prefix + i + 1,
          newLine: null,
        });
      }
      for (let j = 0; j < n; j += 1) {
        out.push({
          kind: 'added',
          text: midNew[j]!,
          oldLine: null,
          newLine: prefix + j + 1,
        });
      }
    }
  }

  for (let k = 0; k < suffix; k += 1) {
    const oldIdx = oldLines.length - suffix + k;
    const newIdx = newLines.length - suffix + k;
    out.push({
      kind: 'context',
      text: oldLines[oldIdx]!,
      oldLine: oldIdx + 1,
      newLine: newIdx + 1,
    });
  }

  return out;
}

export function summarizeLineDiff(lines: readonly DiffLine[]): DiffSummary {
  let added = 0;
  let removed = 0;
  let unchanged = 0;
  for (const line of lines) {
    if (line.kind === 'added') added += 1;
    else if (line.kind === 'removed') removed += 1;
    else unchanged += 1;
  }
  return { added, removed, unchanged };
}
