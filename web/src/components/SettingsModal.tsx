import {
  Check,
  Copy,
  Download,
  FolderOpen,
  Monitor,
  Moon,
  Server,
  Sun,
  Table2,
  X,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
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

interface SettingsModalProps {
  open: boolean;
  initialTab?: SettingsTab;
  workspace: WorkspaceData;
  prefs: UserPreferences;
  onUpdatePrefs: (patch: Partial<UserPreferences>) => void;
  onClose: () => void;
  onNavigateDatabase: () => void;
}

export function SettingsModal({
  open,
  initialTab = 'appearance',
  workspace,
  prefs,
  onUpdatePrefs,
  onClose,
  onNavigateDatabase,
}: SettingsModalProps) {
  const { api, meta, refreshWorkspace, pushToast } = useMote();

  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [dbNameInput, setDbNameInput] = useState(workspace.defaultDatabase?.name ?? '数据表');
  const [includeTrash, setIncludeTrash] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const wasOpenRef = useRef(false);

  useEffect(() => {
    if (open && !wasOpenRef.current) {
      setTab(initialTab);
    }
    wasOpenRef.current = open;
  }, [open, initialTab]);

  useEffect(() => {
    if (open) {
      setDbNameInput(workspace.defaultDatabase?.name ?? '数据表');
    }
  }, [open, workspace.defaultDatabase?.name]);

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
        className="mote-popover flex max-h-[85dvh] w-full max-w-lg flex-col overflow-hidden rounded-[16px]"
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
            </>
          )}
        </div>
      </div>
    </div>
  );
}
