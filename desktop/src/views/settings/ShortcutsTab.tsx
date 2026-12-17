import React, { useEffect, useMemo, useRef, useState } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { KbdCap, ShortcutKeyGroups } from '../../components/ShortcutKeycaps';
import type { ToastItem } from '../../components/ToastHost';
import type { DesktopSettings, UIPrefs } from '../../types/mote';
import {
  DEFAULT_QUICKNOTE_HOTKEY,
  DEFAULT_SHORTCUTS,
  SHORTCUT_LABELS,
  type ShortcutActionId,
  buildUnifiedShortcutGroups,
  collectActiveShortcuts,
  parseRecordedShortcut,
} from '../../utils/shortcuts';
import { BTN_GHOST_XS } from './SettingsPrimitives';

export function ShortcutsTab({
  prefs,
  desktopSettings,
  updatePrefs,
  updateDesktopSettings,
  pushToast,
  onRecordingChange,
}: {
  prefs: UIPrefs;
  desktopSettings: DesktopSettings;
  updatePrefs: (patch: Partial<UIPrefs>) => Promise<void>;
  updateDesktopSettings: (patch: Partial<DesktopSettings>) => Promise<void>;
  pushToast: (t: Omit<ToastItem, 'id'>) => void;
  onRecordingChange?: (recording: boolean) => void;
}) {
  const [recordingShortcutId, setRecordingShortcutId] = useState<ShortcutActionId | null>(null);
  const [hotkeyError, setHotkeyError] = useState<{ id: ShortcutActionId; message: string } | null>(null);
  const hotkeyBoxRefs = useRef<Record<string, HTMLDivElement | null>>({});

  useEffect(() => {
    onRecordingChange?.(Boolean(recordingShortcutId));
    return () => onRecordingChange?.(false);
  }, [onRecordingChange, recordingShortcutId]);

  const saveShortcutBinding = async (id: ShortcutActionId, nextAcc: string, verb: 'updated' | 'disabled' | 'reset') => {
    const label = SHORTCUT_LABELS[id];
    if (id === 'quick_note') {
      await updateDesktopSettings({ quicknote_hotkey: nextAcc });
    } else {
      const nextMap: Record<string, string> = { ...(prefs.shortcuts || {}) };
      if (nextAcc === DEFAULT_SHORTCUTS[id]) {
        delete nextMap[id];
      } else {
        nextMap[id] = nextAcc;
      }
      await updatePrefs({ shortcuts: nextMap });
    }
    pushToast({
      kind: verb === 'disabled' ? 'info' : 'success',
      message:
        verb === 'disabled'
          ? `${label} shortcut disabled`
          : verb === 'reset'
            ? `${label} reset to default`
            : `${label} shortcut updated`,
    });
  };

  useEffect(() => {
    if (!recordingShortcutId) return;
    const onDown = (e: MouseEvent) => {
      const box = hotkeyBoxRefs.current[recordingShortcutId];
      if (!box || !box.contains(e.target as Node)) {
        setRecordingShortcutId(null);
        setHotkeyError(null);
      }
    };
    window.addEventListener('mousedown', onDown);
    return () => window.removeEventListener('mousedown', onDown);
  }, [recordingShortcutId]);

  useEffect(() => {
    if (!recordingShortcutId) return;
    const activeBindings = collectActiveShortcuts(prefs.shortcuts, desktopSettings.quicknote_hotkey);
    const onKey = (e: KeyboardEvent) => {
      e.preventDefault();
      e.stopPropagation();
      const res = parseRecordedShortcut(e, { editingId: recordingShortcutId, activeBindings });
      if (res.action === 'ignore') return;
      if (res.action === 'cancel') {
        setRecordingShortcutId(null);
        setHotkeyError(null);
        return;
      }
      if (res.action === 'clear') {
        const targetId = recordingShortcutId;
        setRecordingShortcutId(null);
        setHotkeyError(null);
        void saveShortcutBinding(targetId, '', 'disabled');
        return;
      }
      if (res.action === 'error') {
        setHotkeyError({ id: recordingShortcutId, message: res.error || 'Invalid shortcut' });
        return;
      }
      if (res.action === 'commit' && res.accelerator) {
        const targetId = recordingShortcutId;
        setRecordingShortcutId(null);
        setHotkeyError(null);
        void saveShortcutBinding(targetId, res.accelerator, 'updated');
      }
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [desktopSettings.quicknote_hotkey, prefs.shortcuts, recordingShortcutId]);

  const shortcutGroups = useMemo(
    () => buildUnifiedShortcutGroups(desktopSettings.quicknote_hotkey, prefs.shortcuts),
    [desktopSettings.quicknote_hotkey, prefs.shortcuts],
  );
  const hasAnyCustomShortcut = useMemo(
    () => shortcutGroups.some((g) => g.rows.some((r) => r.isCustom)),
    [shortcutGroups],
  );

  return (
    <div key="shortcuts" className="mote-view-in space-y-[16px]">
      {hasAnyCustomShortcut && (
        <div className="flex items-center justify-between rounded-[16px] border border-[var(--mote-border)] bg-[var(--mote-card)] px-[16px] py-[9px] text-[12px]">
          <span className="text-[var(--mote-muted)]">Custom keyboard shortcuts active</span>
          <button
            type="button"
            onClick={async () => {
              setRecordingShortcutId(null);
              setHotkeyError(null);
              await updatePrefs({ shortcuts: {} });
              if (desktopSettings.quicknote_hotkey !== DEFAULT_QUICKNOTE_HOTKEY) {
                await updateDesktopSettings({ quicknote_hotkey: DEFAULT_QUICKNOTE_HOTKEY });
              }
              pushToast({ kind: 'success', message: 'All shortcuts reset to defaults' });
            }}
            className={BTN_GHOST_XS}
          >
            Reset all to defaults
          </button>
        </div>
      )}
      {shortcutGroups.map((group) => (
        <div key={group.title} className="mote-card overflow-hidden rounded-[22px]">
          <div className="px-[18px] pt-[12px] pb-[6px] text-[12px] font-semibold text-[var(--mote-muted)]">
            {group.title}
          </div>
          <div className="divide-y divide-[var(--mote-border)]">
            {group.rows.map((row) => {
              if (row.rebindable && row.id) {
                const rowId = row.id;
                const isRecording = recordingShortcutId === rowId;
                const tokens = row.chords[0] || [];
                const rowError = hotkeyError?.id === rowId ? hotkeyError.message : '';
                const testId = rowId === 'quick_note' ? 'quicknote-hotkey-input' : `shortcut-input-${rowId}`;
                const clearTestId = rowId === 'quick_note' ? 'quicknote-hotkey-clear' : `shortcut-clear-${rowId}`;
                return (
                  <div key={rowId} className="space-y-[6px] px-[18px] py-[11px]">
                    <div className="flex items-center justify-between gap-[16px]">
                      <span className="text-[13px] font-medium text-[var(--mote-fg)]">{row.label}</span>

                      <div className="flex shrink-0 items-center gap-[6px]">
                        {row.isCustom && !isRecording && (
                          <button
                            type="button"
                            title="Reset to default shortcut"
                            onClick={() => {
                              setHotkeyError(null);
                              void saveShortcutBinding(rowId, DEFAULT_SHORTCUTS[rowId], 'reset');
                            }}
                            className={BTN_GHOST_XS}
                          >
                            Reset
                          </button>
                        )}

                        {/* Unified Click-to-Record Shortcut Field (click to record; right × clear to disable) */}
                        <div
                          ref={(el) => {
                            hotkeyBoxRefs.current[rowId] = el;
                          }}
                          role="button"
                          tabIndex={0}
                          title={isRecording ? 'Press a shortcut combination' : 'Click to record shortcut'}
                          data-testid={testId}
                          data-recording={isRecording ? 'true' : 'false'}
                          onClick={() => {
                            setHotkeyError(null);
                            setRecordingShortcutId(rowId);
                          }}
                          onKeyDown={(e) => {
                            if (!isRecording && (e.key === 'Enter' || e.key === ' ')) {
                              e.preventDefault();
                              setHotkeyError(null);
                              setRecordingShortcutId(rowId);
                            }
                          }}
                          className={`mote-shortcut-field relative inline-flex h-[28px] select-none items-center justify-center rounded-[10px] cursor-pointer ${
                            isRecording
                              ? 'min-w-[122px]'
                              : tokens.length > 0
                                ? ''
                                : 'min-w-[116px]'
                          }`}
                        >
                          {isRecording ? (
                            <span className="px-[10px] text-[12px] font-medium text-[var(--mote-accent)]">
                              Press shortcut…
                            </span>
                          ) : tokens.length > 0 ? (
                            <>
                              <span className="inline-flex items-center gap-[3px] pr-[26px] pl-[6px]">
                                {tokens.map((tok, i) => (
                                  <KbdCap key={i}>{tok}</KbdCap>
                                ))}
                              </span>
                              <button
                                type="button"
                                title="Disable shortcut"
                                aria-label={`Clear ${row.label} shortcut`}
                                data-testid={clearTestId}
                                onClick={(e) => {
                                  e.stopPropagation();
                                  setHotkeyError(null);
                                  if (recordingShortcutId === rowId) setRecordingShortcutId(null);
                                  void saveShortcutBinding(rowId, '', 'disabled');
                                }}
                                className="absolute top-1/2 right-[4px] inline-flex h-[18px] w-[18px] -translate-y-1/2 items-center justify-center rounded-full text-[var(--mote-muted)]/78 transition-colors hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                              >
                                <X className="h-[11px] w-[11px]" />
                              </button>
                            </>
                          ) : (
                            <span className="px-[10px] text-[12px] text-[var(--mote-placeholder)]">
                              Click to set…
                            </span>
                          )}
                        </div>
                      </div>
                    </div>

                    {rowError ? (
                      <div className="flex items-center gap-[6px] text-[12px] text-[var(--mote-danger)]">
                        <AlertTriangle className="h-[12px] w-[12px] shrink-0" />
                        <span>{rowError}</span>
                      </div>
                    ) : isRecording ? (
                      <div className="flex flex-wrap items-center gap-[5px] text-[12px] text-[var(--mote-muted)]">
                        <span>Press a shortcut combination,</span>
                        <KbdCap>⌫</KbdCap>
                        <span>to clear, or</span>
                        <KbdCap>Esc</KbdCap>
                        <span>to cancel</span>
                      </div>
                    ) : null}
                  </div>
                );
              }
              return (
                <div key={row.label} className="flex items-center justify-between gap-[16px] px-[18px] py-[11px]">
                  <span className="text-[13px] font-normal text-[var(--mote-fg)]">{row.label}</span>
                  <ShortcutKeyGroups chords={row.chords} />
                </div>
              );
            })}
          </div>
        </div>
      ))}
    </div>
  );
}
