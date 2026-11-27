import { useCallback, useEffect, useRef, useState } from 'react';
import type { Editor } from '@tiptap/react';
import {
  CaseSensitive,
  ChevronDown,
  ChevronRight,
  ChevronUp,
  Regex,
  Replace,
  ReplaceAll,
  X,
} from 'lucide-react';
import {
  clearFindSearch,
  getFindReplaceState,
  navigateFindMatch,
  replaceAllFindMatches,
  replaceCurrentFindMatch,
  setFindSearch,
  type FindReplaceState,
} from '../extensions/findReplace';
import { getImeGuardStorage } from '../extensions/imeGuard';

export interface FindReplaceBarProps {
  editor: Editor;
  open: boolean;
  showReplace: boolean;
  readOnly?: boolean;
  compact?: boolean;
  initialQuery?: string;
  focusSignal: number;
  onToggleReplace: () => void;
  onClose: () => void;
  onNotice?: (message: string) => void;
}

export function FindReplaceBar({
  editor,
  open,
  showReplace,
  readOnly = false,
  compact = false,
  initialQuery,
  focusSignal,
  onToggleReplace,
  onClose,
  onNotice,
}: FindReplaceBarProps) {
  const [query, setQuery] = useState('');
  const [replacement, setReplacement] = useState('');
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [useRegex, setUseRegex] = useState(false);
  const [findState, setFindState] = useState<FindReplaceState>(() =>
    getFindReplaceState(editor),
  );

  const findInputRef = useRef<HTMLInputElement>(null);
  const replaceInputRef = useRef<HTMLInputElement>(null);
  const composingRef = useRef(false);
  const lastFocusSignalRef = useRef(0);

  // Sync ProseMirror plugin state into local counter state
  useEffect(() => {
    if (!open) return;
    const sync = () => {
      if (!editor.isDestroyed) {
        setFindState(getFindReplaceState(editor));
      }
    };
    sync();
    editor.on('transaction', sync);
    return () => {
      editor.off('transaction', sync);
    };
  }, [editor, open]);

  // Register as active popup so editor Escape closes FindReplaceBar before calling onEscape
  useEffect(() => {
    if (!open || editor.isDestroyed) return;
    const ime = getImeGuardStorage(editor);
    if (ime) ime.activePopupCount += 1;
    return () => {
      if (ime) ime.activePopupCount = Math.max(0, ime.activePopupCount - 1);
    };
  }, [open, editor]);

  // Focus & prefill search input whenever opened or re-invoked via ⌘F / ⌘⌥F
  useEffect(() => {
    if (!open) return;
    if (focusSignal !== lastFocusSignalRef.current) {
      lastFocusSignalRef.current = focusSignal;
      if (initialQuery && initialQuery.trim()) {
        setQuery(initialQuery);
        setFindSearch(editor, {
          query: initialQuery,
          caseSensitive,
          useRegex,
          revealActive: true,
        });
      }
      requestAnimationFrame(() => {
        const input = findInputRef.current;
        if (input) {
          input.focus();
          input.select();
        }
      });
    }
  }, [open, focusSignal, initialQuery, editor, caseSensitive, useRegex]);

  // Clear decorations on close or unmount
  useEffect(() => {
    if (!open && !editor.isDestroyed) {
      clearFindSearch(editor);
    }
  }, [open, editor]);

  useEffect(() => {
    return () => {
      if (!editor.isDestroyed) {
        clearFindSearch(editor);
      }
    };
  }, [editor]);

  const applySearch = useCallback(
    (nextQuery: string, nextCase: boolean, nextRegex: boolean) => {
      const next = setFindSearch(editor, {
        query: nextQuery,
        caseSensitive: nextCase,
        useRegex: nextRegex,
        revealActive: true,
      });
      setFindState(next);
    },
    [editor],
  );

  const handleClose = useCallback(() => {
    clearFindSearch(editor);
    onClose();
    if (!editor.isDestroyed) {
      editor.commands.focus();
    }
  }, [editor, onClose]);

  const handleFindChange = (value: string) => {
    setQuery(value);
    applySearch(value, caseSensitive, useRegex);
  };

  const handleToggleCase = () => {
    const next = !caseSensitive;
    setCaseSensitive(next);
    applySearch(query, next, useRegex);
  };

  const handleToggleRegex = () => {
    const next = !useRegex;
    setUseRegex(next);
    applySearch(query, caseSensitive, next);
  };

  const handleStep = (delta: 1 | -1) => {
    navigateFindMatch(editor, delta);
    setFindState(getFindReplaceState(editor));
  };

  const handleReplaceCurrent = () => {
    if (readOnly) return;
    replaceCurrentFindMatch(editor, replacement);
    setFindState(getFindReplaceState(editor));
  };

  const handleReplaceAll = () => {
    if (readOnly) return;
    const count = replaceAllFindMatches(editor, replacement);
    setFindState(getFindReplaceState(editor));
    if (count > 0) {
      onNotice?.(`已替换 ${count} 处`);
    }
  };

  const handleBarKeyDown = (e: React.KeyboardEvent) => {
    if (e.nativeEvent.isComposing || composingRef.current) return;

    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      handleClose();
      return;
    }

    const isMod = e.metaKey || e.ctrlKey;
    const keyLower = e.key.toLowerCase();
    const isF = e.code === 'KeyF' || keyLower === 'f' || e.key === 'ƒ';
    const isH = e.code === 'KeyH' || keyLower === 'h';

    if (isMod && !e.altKey && !e.shiftKey && isF) {
      e.preventDefault();
      e.stopPropagation();
      findInputRef.current?.focus();
      findInputRef.current?.select();
      return;
    }

    if (
      !readOnly &&
      ((isMod && e.altKey && isF) || (e.ctrlKey && !e.metaKey && !e.altKey && isH))
    ) {
      e.preventDefault();
      e.stopPropagation();
      if (!showReplace) {
        onToggleReplace();
      }
      requestAnimationFrame(() => {
        replaceInputRef.current?.focus();
        replaceInputRef.current?.select();
      });
    }
  };

  if (!open) return null;

  const total = findState.matches.length;
  const activeDisplay = total > 0 && findState.activeIndex >= 0 ? findState.activeIndex + 1 : 0;
  const countLabel = findState.regexError
    ? '正则有误'
    : !query
      ? ''
      : total === 0
        ? '0 / 0'
        : `${activeDisplay} / ${total}`;

  return (
    <div
      className={`mote-find-bar ${compact ? 'is-compact' : ''} ${
        showReplace && !readOnly ? 'has-replace' : ''
      }`}
      role="dialog"
      aria-label="页内查找与替换"
      data-testid="find-replace-bar"
      onKeyDown={handleBarKeyDown}
    >
      <div className="mote-find-row">
        {!readOnly && (
          <button
            type="button"
            className="mote-find-icon-btn mote-find-expand-btn"
            aria-label={showReplace ? '收起替换栏' : '展开替换栏'}
            aria-expanded={showReplace}
            title={showReplace ? '收起替换' : '展开替换 (⌘⌥F / Ctrl+H)'}
            onMouseDown={(e) => e.preventDefault()}
            onClick={onToggleReplace}
          >
            {showReplace ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
          </button>
        )}

        <div className={`mote-find-input-wrap ${findState.regexError ? 'is-error' : ''}`}>
          <input
            ref={findInputRef}
            type="text"
            className="mote-find-input"
            aria-label="查找内容"
            placeholder="查找…"
            value={query}
            onCompositionStart={() => {
              composingRef.current = true;
            }}
            onCompositionEnd={(e) => {
              composingRef.current = false;
              handleFindChange(e.currentTarget.value);
            }}
            onChange={(e) => handleFindChange(e.target.value)}
            onKeyDown={(e) => {
              if (e.nativeEvent.isComposing || composingRef.current) return;
              if (e.key === 'Enter') {
                e.preventDefault();
                handleStep(e.shiftKey ? -1 : 1);
              }
            }}
          />

          {countLabel && (
            <span
              className={`mote-find-count ${
                findState.regexError ? 'is-error' : total === 0 ? 'is-empty' : ''
              }`}
              data-testid="find-match-count"
              title={findState.regexError ?? undefined}
            >
              {countLabel}
            </span>
          )}
        </div>

        <div className="mote-find-toggles">
          <button
            type="button"
            className={`mote-find-icon-btn ${caseSensitive ? 'is-active' : ''}`}
            aria-label="区分大小写"
            aria-pressed={caseSensitive}
            title="区分大小写"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleToggleCase}
          >
            <CaseSensitive size={14} />
          </button>
          <button
            type="button"
            className={`mote-find-icon-btn ${useRegex ? 'is-active' : ''}`}
            aria-label="使用正则表达式"
            aria-pressed={useRegex}
            title="正则表达式"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleToggleRegex}
          >
            <Regex size={14} />
          </button>
        </div>

        <span className="mote-find-sep" aria-hidden="true" />

        <div className="mote-find-nav">
          <button
            type="button"
            className="mote-find-icon-btn"
            aria-label="上一个匹配"
            title="上一个 (Shift+Enter)"
            disabled={total === 0}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => handleStep(-1)}
          >
            <ChevronUp size={14} />
          </button>
          <button
            type="button"
            className="mote-find-icon-btn"
            aria-label="下一个匹配"
            title="下一个 (Enter)"
            disabled={total === 0}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => handleStep(1)}
          >
            <ChevronDown size={14} />
          </button>
          <button
            type="button"
            className="mote-find-icon-btn"
            aria-label="关闭查找"
            title="关闭 (Esc)"
            onMouseDown={(e) => e.preventDefault()}
            onClick={handleClose}
          >
            <X size={14} />
          </button>
        </div>
      </div>

      {showReplace && !readOnly && (
        <div className="mote-find-row mote-find-row--replace" data-testid="find-replace-row">
          <span className="mote-find-replace-spacer" aria-hidden="true" />
          <div className="mote-find-input-wrap">
            <input
              ref={replaceInputRef}
              type="text"
              className="mote-find-input"
              aria-label="替换为"
              placeholder="替换为…"
              value={replacement}
              onCompositionStart={() => {
                composingRef.current = true;
              }}
              onCompositionEnd={(e) => {
                composingRef.current = false;
                setReplacement(e.currentTarget.value);
              }}
              onChange={(e) => setReplacement(e.target.value)}
              onKeyDown={(e) => {
                if (e.nativeEvent.isComposing || composingRef.current) return;
                if (e.key === 'Enter') {
                  e.preventDefault();
                  if (e.metaKey || e.ctrlKey) {
                    handleReplaceAll();
                  } else {
                    handleReplaceCurrent();
                  }
                }
              }}
            />
          </div>

          <div className="mote-find-replace-actions">
            <button
              type="button"
              className="mote-find-action-btn"
              aria-label="替换当前"
              title="替换当前 (Enter)"
              disabled={total === 0}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleReplaceCurrent}
            >
              <Replace size={13} />
              <span>替换</span>
            </button>
            <button
              type="button"
              className="mote-find-action-btn"
              aria-label="全部替换"
              title="全部替换 (⌘Enter)"
              disabled={total === 0}
              onMouseDown={(e) => e.preventDefault()}
              onClick={handleReplaceAll}
            >
              <ReplaceAll size={13} />
              <span>全部</span>
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
