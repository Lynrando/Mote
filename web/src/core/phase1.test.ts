import { describe, expect, it } from 'vitest';
import {
  RECENT_NOTE_IDS_STORAGE_KEY,
  computeLineDiff,
  expandTemplateContentJson,
  expandTemplateVariablesInText,
  loadRecentNoteIds,
  pushRecentNoteId,
  saveRecentNoteIds,
  summarizeLineDiff,
} from './index';
import {
  createInitialHistoryState,
  findNextValidIndex,
  findPreviousValidIndex,
  pushHistoryEntry,
  stepHistoryBack,
  stepHistoryForward,
  type NavigationHistoryEntry,
} from '../hooks/useNavigationHistory';

describe('Navigation History State Machine', () => {
  const home: NavigationHistoryEntry = { kind: 'view', navTarget: { kind: 'home' } };
  const folderA: NavigationHistoryEntry = {
    kind: 'view',
    navTarget: { kind: 'folder', folderId: 'f1' },
  };
  const note1: NavigationHistoryEntry = {
    kind: 'note',
    noteId: 'n1',
    navTarget: { kind: 'home' },
  };
  const note2: NavigationHistoryEntry = {
    kind: 'note',
    noteId: 'n2',
    navTarget: { kind: 'folder', folderId: 'f1' },
  };
  const note3: NavigationHistoryEntry = {
    kind: 'note',
    noteId: 'n3',
    navTarget: { kind: 'home' },
  };

  it('deduplicates consecutive identical entries and truncates forward stack on new push', () => {
    let s = createInitialHistoryState(home);
    s = pushHistoryEntry(s, home);
    expect(s.entries).toHaveLength(1);
    expect(s.index).toBe(0);

    s = pushHistoryEntry(s, note1);
    s = pushHistoryEntry(s, note1); // consecutive duplicate ignored
    expect(s.entries).toHaveLength(2);
    expect(s.index).toBe(1);

    s = pushHistoryEntry(s, note2);
    expect(s.entries).toHaveLength(3);
    expect(s.index).toBe(2);

    // Go back once -> note1
    const back1 = stepHistoryBack(s);
    expect(back1.entry).toEqual(note1);
    expect(back1.state.index).toBe(1);

    // Pushing note3 truncates forward entry note2
    const pushed = pushHistoryEntry(back1.state, note3);
    expect(pushed.entries).toEqual([home, note1, note3]);
    expect(pushed.index).toBe(2);
    expect(findNextValidIndex(pushed)).toBe(-1);
  });

  it('skips deleted notes when stepping back or forward and updates canGoBack/canGoForward', () => {
    let s = createInitialHistoryState(home);
    s = pushHistoryEntry(s, folderA);
    s = pushHistoryEntry(s, note1);
    s = pushHistoryEntry(s, note2);
    s = pushHistoryEntry(s, note3);

    const liveNotes = new Set(['n1', 'n3']); // n2 was deleted
    const isValid = (entry: NavigationHistoryEntry) =>
      entry.kind === 'view' || (entry.kind === 'note' && liveNotes.has(entry.noteId));

    // Stepping back from n3 skips deleted n2 and lands on n1
    const back1 = stepHistoryBack(s, isValid);
    expect(back1.entry).toEqual(note1);
    expect(back1.state.index).toBe(2);

    // Stepping forward from n1 skips deleted n2 and lands on n3
    const fwd1 = stepHistoryForward(back1.state, isValid);
    expect(fwd1.entry).toEqual(note3);
    expect(fwd1.state.index).toBe(4);

    // If all earlier entries are deleted except nothing (only home is invalid), canGoBack becomes false
    const allDeleted = (entry: NavigationHistoryEntry) =>
      entry.kind === 'note' && entry.noteId === 'n3';
    expect(findPreviousValidIndex(s, allDeleted)).toBe(-1);
    expect(stepHistoryBack(s, allDeleted).entry).toBeNull();
  });
});

describe('Line-Level LCS Diff', () => {
  it('computes clean LCS diffs for insertions, deletions, modifications, and CRLF normalization', () => {
    const oldText = '第一行\r\n第二行（旧）\r\n第三行\r\n第四行';
    const newText = '第一行\n第二行（新）\n第三行\n新增行\n第四行';

    const lines = computeLineDiff(oldText, newText);
    const summary = summarizeLineDiff(lines);

    expect(summary).toEqual({ added: 2, removed: 1, unchanged: 3 });
    expect(lines.map((l) => `${l.kind}:${l.text}`)).toEqual([
      'context:第一行',
      'removed:第二行（旧）',
      'added:第二行（新）',
      'context:第三行',
      'added:新增行',
      'context:第四行',
    ]);
    expect(lines[0]).toMatchObject({ oldLine: 1, newLine: 1 });
    expect(lines[1]).toMatchObject({ oldLine: 2, newLine: null });
    expect(lines[2]).toMatchObject({ oldLine: null, newLine: 2 });
  });

  it('handles empty and identical inputs without spurious blank lines', () => {
    expect(computeLineDiff('', '')).toEqual([]);
    expect(summarizeLineDiff(computeLineDiff('相同\n内容', '相同\n内容'))).toEqual({
      added: 0,
      removed: 0,
      unchanged: 2,
    });

    const addedOnly = computeLineDiff('', '新行1\n新行2');
    expect(addedOnly).toHaveLength(2);
    expect(addedOnly.every((l) => l.kind === 'added')).toBe(true);

    const removedOnly = computeLineDiff('旧行1\n旧行2', '');
    expect(removedOnly).toHaveLength(2);
    expect(removedOnly.every((l) => l.kind === 'removed')).toBe(true);
  });
});

describe('Template Variable Expansion (Pure Deep Clone)', () => {
  it('expands {{date}}, {{time}}, {{datetime}}, and {{weekday}} (星期日..星期六)', () => {
    const sunday = new Date(2026, 10, 29, 9, 5); // 2026-11-29 is Sunday
    expect(
      expandTemplateVariablesInText(
        '日期 {{date}} 时间 {{time}} 完整 {{datetime}} 星期 {{weekday}}',
        sunday,
      ),
    ).toBe('日期 2026-11-29 时间 09:05 完整 2026-11-29 09:05 星期 星期日');

    const friday = new Date(2026, 10, 27, 14, 30); // 2026-11-27 is Friday
    expect(expandTemplateVariablesInText('{{weekday}}', friday)).toBe('星期五');

    const saturday = new Date(2026, 10, 28, 23, 59); // 2026-11-28 is Saturday
    expect(expandTemplateVariablesInText('{{weekday}} {{time}}', saturday)).toBe('星期六 23:59');
  });

  it('deep-clones Tiptap JSON without mutating the original template object', () => {
    const fixedDate = new Date(2026, 10, 27, 10, 8); // Friday 2026-11-27 10:08
    const original = {
      type: 'doc',
      content: [
        {
          type: 'heading',
          attrs: { level: 2 },
          content: [{ type: 'text', text: '{{date}} {{weekday}} 复盘' }],
        },
        {
          type: 'paragraph',
          content: [{ type: 'text', text: '记录于 {{datetime}} ({{time}})' }],
        },
        {
          type: 'moteImage',
          attrs: { sha256: 'abc123', caption: '截图 {{date}}' },
        },
      ],
    };

    const snapshotBefore = JSON.stringify(original);
    const expanded = expandTemplateContentJson(original, fixedDate);

    // Original must remain completely untouched
    expect(JSON.stringify(original)).toBe(snapshotBefore);
    expect(expanded).not.toBe(original);
    expect(expanded.content).not.toBe(original.content);

    // Expanded has all variables resolved
    expect(expanded.content[0]?.content?.[0]?.text).toBe('2026-11-27 星期五 复盘');
    expect(expanded.content[1]?.content?.[0]?.text).toBe('记录于 2026-11-27 10:08 (10:08)');
    expect((expanded.content[2]?.attrs as { caption: string }).caption).toBe('截图 2026-11-27');

    // Mutating expanded does not mutate original
    (expanded.content[0]!.content![0] as { text: string }).text = 'MUTATED';
    expect(original.content[0]?.content?.[0]?.text).toBe('{{date}} {{weekday}} 复盘');
  });
});

describe('Recent Opened Notes Persistence', () => {
  it('deduplicates, caps at 8 items, and gracefully handles corrupt localStorage', () => {
    const store = new Map<string, string>();
    const mockStorage = {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, v);
      },
    };

    let list: string[] = [];
    for (let i = 1; i <= 10; i += 1) {
      list = pushRecentNoteId(list, `note-${i}`);
    }
    expect(list).toHaveLength(8);
    expect(list[0]).toBe('note-10');
    expect(list[7]).toBe('note-3');

    list = pushRecentNoteId(list, 'note-5');
    expect(list[0]).toBe('note-5');
    expect(list).toHaveLength(8);

    saveRecentNoteIds(list, mockStorage);
    expect(loadRecentNoteIds(mockStorage)).toEqual(list);

    store.set(RECENT_NOTE_IDS_STORAGE_KEY, '{invalid-json');
    expect(loadRecentNoteIds(mockStorage)).toEqual([]);
  });
});
