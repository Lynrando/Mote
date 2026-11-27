import {
  Check,
  Copy,
  Download,
  FileArchive,
  FileText,
  FolderOpen,
  Keyboard,
  Loader2,
  Monitor,
  Moon,
  Server,
  Sun,
  Table2,
  Upload,
  X,
} from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import type { DesktopSettingsPatch, ImportMarkdownFile, ImportResult } from '../core';
import { useMote } from '../hooks/moteContext';
import type {
  FontSizeOption,
  ThemeMode,
  TypographyTheme,
  UserPreferences,
} from '../hooks/usePreferences';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { downloadBlobFile } from './ui/utils';

export type SettingsTab = 'appearance' | 'database' | 'local';

const HOTKEY_PRESETS = ['Alt+Space', 'Cmd+Shift+N', 'Ctrl+Shift+M'] as const;

interface SettingsModalProps {
  open: boolean;
  initialTab?: SettingsTab;
  workspace: WorkspaceData;
  prefs: UserPreferences;
  onUpdatePrefs: (patch: Partial<UserPreferences>) => void;
  onClose: () => void;
  onNavigateDatabase: () => void;
  onOpenShortcuts?: () => void;
}

async function readFileText(file: File): Promise<string> {
  if (typeof file.text === 'function') {
    return file.text();
  }
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '');
    reader.onerror = () => reject(reader.error ?? new Error('无法读取文件'));
    reader.readAsText(file);
  });
}

function QuietSwitch({
  checked,
  disabled,
  onChange,
  ariaLabel,
  testId,
}: {
  checked: boolean;
  disabled?: boolean;
  onChange: (next: boolean) => void;
  ariaLabel: string;
  testId?: string;
}) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={ariaLabel}
      data-testid={testId}
      disabled={disabled}
      onClick={() => onChange(!checked)}
      className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors disabled:opacity-50 ${
        checked ? 'bg-[var(--accent)]' : 'bg-[var(--border-subtle)]'
      }`}
    >
      <span
        className={`inline-block h-3.5 w-3.5 transform rounded-full bg-white shadow-sm transition-transform ${
          checked ? 'translate-x-[18px]' : 'translate-x-[3px]'
        }`}
      />
    </button>
  );
}

export function SettingsModal({
  open,
  initialTab = 'appearance',
  workspace,
  prefs,
  onUpdatePrefs,
  onClose,
  onNavigateDatabase,
  onOpenShortcuts,
}: SettingsModalProps) {
  const {
    api,
    meta,
    desktopSettings,
    refreshDesktopSettings,
    updateDesktopSettings,
    refreshWorkspace,
    pushToast,
  } = useMote();

  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [dbNameInput, setDbNameInput] = useState(workspace.defaultDatabase?.name ?? '数据表');
  const [includeTrash, setIncludeTrash] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  // Desktop settings local draft
  const [hotkeyDraft, setHotkeyDraft] = useState(desktopSettings.quicknote_hotkey);
  const [savingDesktop, setSavingDesktop] = useState(false);

  // Import state
  const [importFolderId, setImportFolderId] = useState<string>('');
  const [importing, setImporting] = useState(false);
  const [importKind, setImportKind] = useState<'markdown' | 'zip' | null>(null);
  const [importResult, setImportResult] = useState<ImportResult | null>(null);
  const [importError, setImportError] = useState<string | null>(null);
  const mdInputRef = useRef<HTMLInputElement>(null);
  const zipInputRef = useRef<HTMLInputElement>(null);

  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      setTab(initialTab);
      setImportError(null);
      void refreshDesktopSettings();
    }
    wasOpenRef.current = open;
  }, [open, initialTab, refreshDesktopSettings]);

  useEffect(() => {
    if (open) {
      setDbNameInput(workspace.defaultDatabase?.name ?? '数据表');
    }
  }, [open, workspace.defaultDatabase?.name]);

  useEffect(() => {
    setHotkeyDraft(desktopSettings.quicknote_hotkey);
  }, [desktopSettings.quicknote_hotkey]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, onClose]);

  const folderOptions = useMemo(() => {
    return workspace.liveFolders
      .map((f) => ({
        id: f.id,
        label: workspace.folderPathById.get(f.id) || f.name,
      }))
      .sort((a, b) => a.label.localeCompare(b.label, 'zh-CN'));
  }, [workspace.liveFolders, workspace.folderPathById]);

  if (!open) return null;

  const origin =
    typeof window !== 'undefined' && window.location?.origin
      ? window.location.origin
      : 'http://127.0.0.1:5230';
  const mcpUrl = `${origin}${meta?.mcp_endpoint || '/mcp'}`;

  const copyText = (key: string, value: string) => {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      void navigator.clipboard.writeText(value);
    }
    setCopiedKey(key);
    setTimeout(() => setCopiedKey((cur) => (cur === key ? null : cur)), 1500);
  };

  const handlePatchDesktop = async (patch: DesktopSettingsPatch, successTitle?: string) => {
    setSavingDesktop(true);
    try {
      await updateDesktopSettings(patch);
      if (successTitle) {
        pushToast({ tone: 'success', title: successTitle });
      }
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '保存桌面设置失败',
        description: err instanceof Error ? err.message : undefined,
      });
    } finally {
      setSavingDesktop(false);
    }
  };

  const handleSaveHotkey = async (hotkeyValue: string) => {
    const trimmed = hotkeyValue.trim();
    if (!trimmed) {
      pushToast({ tone: 'warning', title: '快捷键不能为空' });
      return;
    }
    setHotkeyDraft(trimmed);
    await handlePatchDesktop(
      { quicknote_hotkey: trimmed },
      `随手记快捷键已更新为 ${trimmed}`,
    );
  };

  const handleImportMarkdownFiles = async (fileList: FileList | null) => {
    if (!fileList || fileList.length === 0 || importing) return;
    const selected = Array.from(fileList);
    setImporting(true);
    setImportKind('markdown');
    setImportError(null);
    setImportResult(null);
    try {
      const files: ImportMarkdownFile[] = await Promise.all(
        selected.map(async (f) => {
          const relPath =
            (f as File & { webkitRelativePath?: string }).webkitRelativePath?.trim() || f.name;
          const content = await readFileText(f);
          return { path: relPath, content };
        }),
      );
      const res = await api.importMarkdown({
        files,
        folder_id: importFolderId || null,
      });
      setImportResult(res);
      await refreshWorkspace();
      pushToast({
        tone: 'success',
        title: `已导入 ${res.notes_created} 篇 Markdown 文档`,
        description:
          res.links_resolved > 0 ? `自动连通 ${res.links_resolved} 条双链` : undefined,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : '导入 Markdown 失败';
      setImportError(msg);
      pushToast({ tone: 'error', title: '导入失败', description: msg });
    } finally {
      setImporting(false);
      setImportKind(null);
      if (mdInputRef.current) mdInputRef.current.value = '';
    }
  };

  const handleImportZipFile = async (fileList: FileList | null) => {
    const file = fileList?.[0];
    if (!file || importing) return;
    setImporting(true);
    setImportKind('zip');
    setImportError(null);
    setImportResult(null);
    try {
      const res = await api.importZip(file, importFolderId || null);
      setImportResult(res);
      await refreshWorkspace();
      pushToast({
        tone: 'success',
        title: `已导入 ${res.notes_created} 篇文档`,
        description:
          res.blobs_created > 0 || res.links_resolved > 0
            ? `新建 ${res.folders_created} 个目录 · ${res.blobs_created} 张图片 · 连通 ${res.links_resolved} 条双链`
            : undefined,
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : '导入 .zip 压缩包失败';
      setImportError(msg);
      pushToast({ tone: 'error', title: '导入压缩包失败', description: msg });
    } finally {
      setImporting(false);
      setImportKind(null);
      if (zipInputRef.current) zipInputRef.current.value = '';
    }
  };

  const handleExportZip = async () => {
    setExporting(true);
    try {
      const url = api.exportZipUrl(includeTrash);
      const res = await fetch(url);
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const blob = await res.blob();
      const dateStr = new Date().toISOString().slice(0, 10);
      const filename = `mote-backup-${dateStr}.zip`;
      downloadBlobFile(filename, blob, 'application/zip');
      pushToast({ tone: 'success', title: `已导出 ${filename}` });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '导出失败',
        description: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setExporting(false);
    }
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/25 p-4 backdrop-blur-[1px]"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-label="设置"
        data-testid="settings-modal"
        className="mote-popover flex max-h-[86dvh] w-full max-w-xl flex-col overflow-hidden rounded-[16px]"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border-faint)] px-5 py-3.5">
          <div className="flex items-center gap-3">
            <h2 className="text-sm font-medium text-[var(--text-primary)]">设置</h2>
            <div className="inline-flex items-center gap-0.5 rounded-[12px] bg-[var(--bg-subtle)] p-0.5 text-xs">
              {(
                [
                  { id: 'appearance', label: '外观与排版' },
                  { id: 'database', label: '数据表' },
                  { id: 'local', label: '本地数据与导出' },
                ] as const
              ).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => setTab(item.id)}
                  className={`rounded-[10px] px-2.5 py-1 transition-colors ${
                    tab === item.id
                      ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] mote-frame'
                      : 'text-[var(--text-secondary)] hover:text-[var(--text-primary)]'
                  }`}
                >
                  {item.label}
                </button>
              ))}
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭设置"
            className="rounded-[8px] p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 space-y-5 overflow-y-auto p-5 mote-scroll">
          {tab === 'appearance' && (
            <>
              {/* Theme Mode */}
              <section>
                <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">色彩模式</h3>
                <div className="grid grid-cols-3 gap-2">
                  {(
                    [
                      { id: 'light', label: '浅色纸面', icon: Sun },
                      { id: 'dark', label: '深色静谧', icon: Moon },
                      { id: 'system', label: '跟随系统', icon: Monitor },
                    ] as Array<{ id: ThemeMode; label: string; icon: typeof Sun }>
                  ).map((item) => {
                    const Icon = item.icon;
                    const active = prefs.theme === item.id;
                    return (
                      <button
                        key={item.id}
                        type="button"
                        onClick={() => onUpdatePrefs({ theme: item.id })}
                        className={`flex items-center justify-center gap-1.5 rounded-[10px] px-3 py-2 text-xs font-medium transition-colors ${
                          active
                            ? 'bg-[var(--accent-soft)] text-[var(--accent)] ring-1 ring-[var(--accent)]'
                            : 'bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]'
                        }`}
                      >
                        <Icon className="h-3.5 w-3.5" />
                        {item.label}
                      </button>
                    );
                  })}
                </div>
              </section>

              {/* Typography Preset: Feishu (default) / Craft */}
              <section>
                <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">排版风格</h3>
                <div className="grid grid-cols-2 gap-2">
                  {(
                    [
                      {
                        id: 'feishu',
                        label: '飞书静谧（默认）',
                        desc: '16px / 1.625 行高，Medium 标题，舒展中文阅读',
                      },
                      {
                        id: 'craft',
                        label: 'Craft 现代',
                        desc: '15px / 紧凑段距，Bold 标题与虚线分隔',
                      },
                    ] as Array<{ id: TypographyTheme; label: string; desc: string }>
                  ).map((opt) => {
                    const active = prefs.typography === opt.id;
                    return (
                      <button
                        key={opt.id}
                        type="button"
                        data-testid={`typography-${opt.id}`}
                        onClick={() => onUpdatePrefs({ typography: opt.id })}
                        className={`rounded-[12px] p-3 text-left transition-colors ${
                          active
                            ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)]'
                            : 'bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        <div
                          className={`text-xs font-medium ${
                            active ? 'text-[var(--accent)]' : 'text-[var(--text-primary)]'
                          }`}
                        >
                          {opt.label}
                        </div>
                        <div className="mt-1 text-[11px] leading-relaxed text-[var(--text-secondary)]">
                          {opt.desc}
                        </div>
                      </button>
                    );
                  })}
                </div>
              </section>

              {/* Page Width & Font Size */}
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <section>
                  <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">页面宽度</h3>
                  <div className="grid grid-cols-2 gap-1.5">
                    <button
                      type="button"
                      onClick={() => onUpdatePrefs({ widePage: false })}
                      className={`rounded-[10px] py-2 text-xs transition-colors ${
                        !prefs.widePage
                          ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)] ring-1 ring-[var(--accent)]'
                          : 'bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                      }`}
                    >
                      标准 (820px)
                    </button>
                    <button
                      type="button"
                      onClick={() => onUpdatePrefs({ widePage: true })}
                      className={`rounded-[10px] py-2 text-xs transition-colors ${
                        prefs.widePage
                          ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)] ring-1 ring-[var(--accent)]'
                          : 'bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                      }`}
                    >
                      宽页 (1120px)
                    </button>
                  </div>
                </section>

                <section>
                  <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">正文字号</h3>
                  <div className="grid grid-cols-3 gap-1.5">
                    {(
                      [
                        { id: 'sm', label: '紧凑' },
                        { id: 'md', label: '标准' },
                        { id: 'lg', label: '舒适' },
                      ] as Array<{ id: FontSizeOption; label: string }>
                    ).map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        onClick={() => onUpdatePrefs({ fontSize: opt.id })}
                        className={`rounded-[10px] py-2 text-xs transition-colors ${
                          prefs.fontSize === opt.id
                            ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)] ring-1 ring-[var(--accent)]'
                            : 'bg-[var(--bg-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </section>
              </div>

              {/* Desktop & Paste Settings */}
              <section
                data-testid="settings-desktop-section"
                className="space-y-3.5 rounded-[14px] bg-[var(--bg-subtle)] p-4"
              >
                <div>
                  <h3 className="text-xs font-medium text-[var(--text-primary)]">桌面端与粘贴</h3>
                  <p className="mt-0.5 text-[11px] text-[var(--text-muted)]">
                    配置粘贴图片本地化、系统托盘行为与全局随手记快捷键
                  </p>
                </div>

                <div className="flex items-center justify-between gap-4">
                  <div className="min-w-0">
                    <div className="text-xs font-medium text-[var(--text-primary)]">
                      粘贴外链图片时自动转存到本地
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)]">
                      复制网页富文本时自动抓取远程图片并写入本地 CAS 附件库
                    </div>
                  </div>
                  <QuietSwitch
                    checked={desktopSettings.auto_localize_images}
                    disabled={savingDesktop}
                    ariaLabel="粘贴外链图片时自动转存到本地"
                    testId="toggle-auto-localize-images"
                    onChange={(next) => void handlePatchDesktop({ auto_localize_images: next })}
                  />
                </div>

                <div className="flex items-center justify-between gap-4 border-t border-[var(--border-faint)] pt-3">
                  <div className="min-w-0">
                    <div className="text-xs font-medium text-[var(--text-primary)]">
                      关闭窗口时隐藏到系统托盘
                    </div>
                    <div className="text-[11px] text-[var(--text-muted)]">
                      保持本地服务常驻后台，随时通过快捷键唤起随手记
                    </div>
                  </div>
                  <QuietSwitch
                    checked={desktopSettings.hide_on_close}
                    disabled={savingDesktop}
                    ariaLabel="关闭窗口时隐藏到系统托盘"
                    testId="toggle-hide-on-close"
                    onChange={(next) => void handlePatchDesktop({ hide_on_close: next })}
                  />
                </div>

                <div className="space-y-2 border-t border-[var(--border-faint)] pt-3">
                  <div className="text-xs font-medium text-[var(--text-primary)]">
                    Quick Note 全局快捷键
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    {HOTKEY_PRESETS.map((preset) => {
                      const active = desktopSettings.quicknote_hotkey === preset;
                      return (
                        <button
                          key={preset}
                          type="button"
                          disabled={savingDesktop}
                          data-testid={`hotkey-preset-${preset}`}
                          onClick={() => void handleSaveHotkey(preset)}
                          className={`rounded-[8px] px-2.5 py-1 font-mono text-[11px] transition-colors ${
                            active
                              ? 'bg-[var(--accent-soft)] font-medium text-[var(--accent)] ring-1 ring-[var(--accent)]'
                              : 'bg-[var(--bg-paper)] text-[var(--text-secondary)] mote-frame hover:text-[var(--text-primary)]'
                          }`}
                        >
                          {preset}
                        </button>
                      );
                    })}
                  </div>
                  <div className="flex items-center gap-2 pt-0.5">
                    <input
                      type="text"
                      value={hotkeyDraft}
                      onChange={(e) => setHotkeyDraft(e.target.value)}
                      onKeyDown={(e) => {
                        if (e.key === 'Enter') {
                          e.preventDefault();
                          void handleSaveHotkey(hotkeyDraft);
                        }
                      }}
                      placeholder="例如 Alt+Space 或 Cmd+Shift+N"
                      aria-label="Quick Note 全局快捷键"
                      data-testid="quicknote-hotkey-input"
                      className="min-w-0 flex-1 rounded-[10px] bg-[var(--bg-paper)] px-3 py-1.5 font-mono text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)]"
                    />
                    <button
                      type="button"
                      disabled={
                        savingDesktop ||
                        !hotkeyDraft.trim() ||
                        hotkeyDraft.trim() === desktopSettings.quicknote_hotkey
                      }
                      onClick={() => void handleSaveHotkey(hotkeyDraft)}
                      data-testid="quicknote-hotkey-save-btn"
                      className="shrink-0 rounded-[10px] bg-[var(--bg-paper)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--bg-hover)] disabled:opacity-45"
                    >
                      保存
                    </button>
                  </div>
                </div>
              </section>

              {/* Shortcuts cheatsheet trigger */}
              {onOpenShortcuts && (
                <div className="flex items-center justify-between rounded-[12px] bg-[var(--bg-subtle)]/70 px-4 py-2.5 text-xs">
                  <span className="flex items-center gap-2 text-[var(--text-secondary)]">
                    <Keyboard className="h-3.5 w-3.5 opacity-70" />
                    查看全部键盘快捷键与块语法速查
                  </span>
                  <button
                    type="button"
                    onClick={() => {
                      onClose();
                      onOpenShortcuts();
                    }}
                    className="inline-flex items-center gap-1.5 rounded-[8px] bg-[var(--bg-paper)] px-2.5 py-1 text-xs font-medium text-[var(--text-primary)] mote-frame hover:bg-[var(--bg-hover)]"
                  >
                    <span>快捷键速查</span>
                    <kbd className="font-mono text-[10px] text-[var(--text-muted)]">⌘/</kbd>
                  </button>
                </div>
              )}
            </>
          )}

          {tab === 'database' && (
            <section className="rounded-[14px] bg-[var(--bg-subtle)] p-4">
              <div className="flex items-start justify-between gap-3">
                <div>
                  <div className="flex items-center gap-1.5 text-sm font-medium text-[var(--text-primary)]">
                    <Table2 className="h-4 w-4 text-[var(--icon-primary)] opacity-75" />
                    <span>单数据表（按需启用）</span>
                  </div>
                  <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                    默认完全隐身以保持文档纸面的安静。当需要结构化属性（状态、评分、日期、筛选视图）集中管理书单、项目或清单时，可在此启用唯一的单数据表。
                  </p>
                </div>
                {!workspace.defaultDatabase && (
                  <button
                    type="button"
                    data-testid="settings-enable-db-btn"
                    onClick={async () => {
                      await api.enableDatabase();
                      await refreshWorkspace();
                      pushToast({ tone: 'success', title: '已启用单数据表' });
                    }}
                    className="shrink-0 rounded-[10px] bg-[var(--text-primary)] px-3.5 py-1.5 text-xs font-medium text-[var(--bg-paper)] hover:opacity-90"
                  >
                    启用数据表
                  </button>
                )}
              </div>

              {workspace.defaultDatabase && (
                <div className="mt-4 flex flex-wrap items-center gap-2 border-t border-[var(--border-faint)] pt-3.5">
                  <input
                    type="text"
                    value={dbNameInput}
                    onChange={(e) => setDbNameInput(e.target.value)}
                    aria-label="数据表名称"
                    className="min-w-[140px] flex-1 rounded-[10px] bg-[var(--bg-paper)] px-3 py-1.5 text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)]"
                  />
                  <button
                    type="button"
                    onClick={async () => {
                      const trimmed = dbNameInput.trim();
                      if (!trimmed) return;
                      await api.patchDatabase({ name: trimmed });
                      await refreshWorkspace();
                      pushToast({ tone: 'success', title: `已重命名为「${trimmed}」` });
                    }}
                    className="rounded-[10px] bg-[var(--bg-paper)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] mote-frame hover:bg-[var(--bg-hover)]"
                  >
                    保存名称
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      onClose();
                      onNavigateDatabase();
                    }}
                    className="rounded-[10px] bg-[var(--accent-soft)] px-3 py-1.5 text-xs font-medium text-[var(--accent)] hover:opacity-90"
                  >
                    打开数据表
                  </button>
                  <button
                    type="button"
                    data-testid="settings-hide-db-btn"
                    onClick={async () => {
                      await api.deleteDatabase();
                      await refreshWorkspace();
                      pushToast({
                        tone: 'info',
                        title: '已隐藏数据表入口',
                        description: '原有数据仍安全保留在本地，随时可重新启用。',
                      });
                    }}
                    className="rounded-[10px] px-2.5 py-1.5 text-xs text-[var(--text-muted)] hover:bg-[var(--danger-soft)] hover:text-[var(--danger)]"
                  >
                    隐藏
                  </button>
                </div>
              )}
            </section>
          )}

          {tab === 'local' && (
            <>
              {/* Import Markdown / Obsidian Vault (.md / .zip) */}
              <section
                data-testid="settings-import-section"
                className="space-y-3 rounded-[14px] bg-[var(--bg-subtle)] p-4"
              >
                <div>
                  <div className="flex items-center gap-1.5 text-sm font-medium text-[var(--text-primary)]">
                    <Upload className="h-4 w-4 opacity-70" />
                    <span>导入 Markdown / Obsidian</span>
                  </div>
                  <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                    支持批量导入 <code className="font-mono text-[11px]">.md</code> 文档，或直接上传 Obsidian Vault / Mote 备份 <code className="font-mono text-[11px]">.zip</code> 包，自动还原目录层级、YAML 标签、图片附件与 <code className="font-mono text-[11px]">[[双链]]</code>。
                  </p>
                </div>

                {/* Target folder selector */}
                <div className="flex items-center gap-2.5 text-xs">
                  <label
                    htmlFor="import-target-folder"
                    className="shrink-0 text-[var(--text-muted)]"
                  >
                    目标目录
                  </label>
                  <select
                    id="import-target-folder"
                    value={importFolderId}
                    disabled={importing}
                    onChange={(e) => setImportFolderId(e.target.value)}
                    data-testid="import-target-folder-select"
                    className="min-w-0 flex-1 rounded-[10px] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs text-[var(--text-primary)] outline-none mote-frame focus:ring-1 focus:ring-[var(--accent)] disabled:opacity-50"
                  >
                    <option value="">根目录（我的文档）</option>
                    {folderOptions.map((opt) => (
                      <option key={opt.id} value={opt.id}>
                        {opt.label}
                      </option>
                    ))}
                  </select>
                </div>

                {/* Hidden file inputs */}
                <input
                  ref={mdInputRef}
                  type="file"
                  accept=".md,.markdown,text/markdown"
                  multiple
                  aria-label="选择 Markdown 文件"
                  data-testid="import-md-input"
                  className="hidden"
                  onChange={(e) => void handleImportMarkdownFiles(e.target.files)}
                />
                <input
                  ref={zipInputRef}
                  type="file"
                  accept=".zip,application/zip"
                  aria-label="选择 Zip 压缩包"
                  data-testid="import-zip-input"
                  className="hidden"
                  onChange={(e) => void handleImportZipFile(e.target.files)}
                />

                <div className="flex flex-wrap items-center gap-2 pt-0.5">
                  <button
                    type="button"
                    disabled={importing}
                    onClick={() => mdInputRef.current?.click()}
                    data-testid="import-md-btn"
                    className="inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--bg-paper)] px-3 py-2 text-xs font-medium text-[var(--text-primary)] mote-frame transition-colors hover:bg-[var(--bg-hover)] disabled:opacity-50"
                  >
                    {importing && importKind === 'markdown' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <FileText className="h-3.5 w-3.5 opacity-70" />
                    )}
                    选择 .md 文件（可多选）
                  </button>

                  <button
                    type="button"
                    disabled={importing}
                    onClick={() => zipInputRef.current?.click()}
                    data-testid="import-zip-btn"
                    className="inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--text-primary)] px-3.5 py-2 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-50"
                  >
                    {importing && importKind === 'zip' ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <FileArchive className="h-3.5 w-3.5" />
                    )}
                    上传 .zip 压缩包
                  </button>
                </div>

                {importing && (
                  <div
                    data-testid="import-loading"
                    className="flex items-center gap-2 text-xs text-[var(--text-secondary)]"
                  >
                    <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--accent)]" />
                    <span>正在导入并解析目录、图片与双链…</span>
                  </div>
                )}

                {importError && (
                  <div
                    data-testid="import-error"
                    className="rounded-[10px] bg-[var(--danger-soft)] px-3 py-2 text-xs text-[var(--danger)]"
                  >
                    {importError}
                  </div>
                )}

                {importResult && (
                  <div
                    data-testid="import-result-summary"
                    className="rounded-[12px] bg-[var(--bg-paper)] p-3 mote-frame"
                  >
                    <div className="mb-2 flex items-center gap-1.5 text-xs font-medium text-[var(--text-primary)]">
                      <Check className="h-3.5 w-3.5 text-emerald-600 dark:text-emerald-400" />
                      <span>导入完成</span>
                    </div>
                    <div className="grid grid-cols-4 gap-2 text-center">
                      <div className="rounded-[8px] bg-[var(--bg-subtle)] py-1.5">
                        <div className="text-sm font-semibold tabular-nums text-[var(--text-primary)]">
                          {importResult.notes_created}
                        </div>
                        <div className="text-[10px] text-[var(--text-muted)]">新建笔记</div>
                      </div>
                      <div className="rounded-[8px] bg-[var(--bg-subtle)] py-1.5">
                        <div className="text-sm font-semibold tabular-nums text-[var(--text-primary)]">
                          {importResult.folders_created}
                        </div>
                        <div className="text-[10px] text-[var(--text-muted)]">新建目录</div>
                      </div>
                      <div className="rounded-[8px] bg-[var(--bg-subtle)] py-1.5">
                        <div className="text-sm font-semibold tabular-nums text-[var(--text-primary)]">
                          {importResult.blobs_created}
                        </div>
                        <div className="text-[10px] text-[var(--text-muted)]">导入图片</div>
                      </div>
                      <div className="rounded-[8px] bg-[var(--bg-subtle)] py-1.5">
                        <div className="text-sm font-semibold tabular-nums text-[var(--text-primary)]">
                          {importResult.links_resolved}
                        </div>
                        <div className="text-[10px] text-[var(--text-muted)]">连通双链</div>
                      </div>
                    </div>
                  </div>
                )}
              </section>

              {/* Export full Markdown .zip */}
              <section className="rounded-[14px] bg-[var(--bg-subtle)] p-4">
                <h3 className="text-sm font-medium text-[var(--text-primary)]">
                  导出全库 Markdown + 附件 (.zip)
                </h3>
                <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                  按原始多级文件夹结构导出全部文档（标准 Markdown + YAML Frontmatter）与全部本地图片附件，零格式锁定。
                </p>

                <label className="mt-3 flex items-center gap-2 text-xs text-[var(--text-secondary)]">
                  <input
                    type="checkbox"
                    checked={includeTrash}
                    onChange={(e) => setIncludeTrash(e.target.checked)}
                    className="rounded border-[var(--border-subtle)]"
                  />
                  <span>同时包含回收站中的文档</span>
                </label>

                <div className="mt-4 flex items-center gap-3">
                  <button
                    type="button"
                    disabled={exporting}
                    onClick={() => void handleExportZip()}
                    data-testid="export-zip-btn"
                    className="inline-flex items-center gap-1.5 rounded-[10px] bg-[var(--text-primary)] px-3.5 py-2 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-88 disabled:opacity-50"
                  >
                    <Download className="h-3.5 w-3.5" />
                    {exporting ? '正在打包…' : '一键导出 .zip'}
                  </button>
                  <span className="text-xs text-[var(--text-muted)]">
                    当前共 {workspace.liveNotes.length} 篇文档
                  </span>
                </div>
              </section>

              {/* Local Go Service & MCP info */}
              <section className="space-y-2.5 rounded-[14px] bg-[var(--bg-subtle)] p-4 text-xs">
                <div className="flex items-center gap-1.5 text-sm font-medium text-[var(--text-primary)]">
                  <Server className="h-4 w-4 opacity-70" />
                  <span>本地服务与 MCP 接口</span>
                </div>

                <div className="flex items-center justify-between gap-2 pt-1">
                  <span className="text-[var(--text-muted)]">本地服务地址</span>
                  <button
                    type="button"
                    onClick={() => copyText('origin', origin)}
                    className="inline-flex items-center gap-1.5 rounded-[8px] px-2 py-1 font-mono text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                  >
                    <span>{origin}</span>
                    {copiedKey === 'origin' ? (
                      <Check className="h-3 w-3 text-emerald-600" />
                    ) : (
                      <Copy className="h-3 w-3 opacity-60" />
                    )}
                  </button>
                </div>

                <div className="flex items-center justify-between gap-2">
                  <span className="text-[var(--text-muted)]">MCP 端点</span>
                  <button
                    type="button"
                    onClick={() => copyText('mcp', mcpUrl)}
                    className="inline-flex items-center gap-1.5 rounded-[8px] px-2 py-1 font-mono text-[11px] text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                  >
                    <span>{mcpUrl}</span>
                    {copiedKey === 'mcp' ? (
                      <Check className="h-3 w-3 text-emerald-600" />
                    ) : (
                      <Copy className="h-3 w-3 opacity-60" />
                    )}
                  </button>
                </div>

                {meta?.data_dir && (
                  <div className="flex items-center justify-between gap-2">
                    <span className="flex items-center gap-1 text-[var(--text-muted)]">
                      <FolderOpen className="h-3.5 w-3.5" />
                      本地数据目录
                    </span>
                    <span className="max-w-[240px] truncate font-mono text-[11px] text-[var(--text-secondary)]">
                      {meta.data_dir}
                    </span>
                  </div>
                )}
              </section>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
