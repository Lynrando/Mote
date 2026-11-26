import {
  AlertTriangle,
  Check,
  Cloud,
  Copy,
  Download,
  Monitor,
  Moon,
  RefreshCw,
  ShieldAlert,
  Sun,
  Table2,
  Unplug,
  X,
} from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { SYS_DEFAULT_DATABASE_ID } from '../core';
import { exportWorkspaceToZip } from '../export';
import { useMote } from '../hooks/moteContext';
import type {
  FontSizeOption,
  LineWidthOption,
  ThemeMode,
  UserPreferences,
} from '../hooks/usePreferences';
import type { WorkspaceData } from '../hooks/useWorkspaceData';
import { downloadBlobFile, formatFullDateTime, isLocalOrPrivateHost } from './ui/utils';

export type SettingsTab = 'sync' | 'appearance' | 'export';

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
  const {
    services,
    syncStatus,
    serverUrl,
    isConnected,
    deviceId,
    connectServer,
    disconnectServer,
    triggerSync,
    pushToast,
  } = useMote();
  const { repo, blobStore } = services;

  const [tab, setTab] = useState<SettingsTab>(initialTab);
  const [urlInput, setUrlInput] = useState(serverUrl);
  const [tokenInput, setTokenInput] = useState('');
  const [probing, setProbing] = useState(false);
  const [probeMessage, setProbeMessage] = useState<string | null>(null);
  const [connecting, setConnecting] = useState(false);
  const [copiedDevice, setCopiedDevice] = useState(false);

  const [exporting, setExporting] = useState(false);
  const [includeTrash, setIncludeTrash] = useState(false);
  const [exportSummary, setExportSummary] = useState<string | null>(null);

  const [dbNameInput, setDbNameInput] = useState(workspace.defaultDatabase?.name ?? '数据表');

  const wasOpenRef = useRef(false);

  // Initialize active tab & ephemeral notices ONLY on the open transition (never jump tabs on serverUrl update)
  useEffect(() => {
    if (open && !wasOpenRef.current) {
      setTab(initialTab);
      setProbeMessage(null);
      setExportSummary(null);
    }
    wasOpenRef.current = open;
  }, [open, initialTab]);

  useEffect(() => {
    if (open) {
      setUrlInput(serverUrl);
    }
  }, [open, serverUrl]);

  useEffect(() => {
    if (open) {
      setDbNameInput(workspace.defaultDatabase?.name ?? '数据表');
    }
  }, [open, workspace.defaultDatabase?.name]);

  if (!open) return null;

  const effectiveTargetUrl =
    urlInput.trim() || (typeof window !== 'undefined' ? window.location.origin : '');
  const showInsecurePublicWarning =
    isConnected &&
    syncStatus.authMode === 'none' &&
    effectiveTargetUrl &&
    !isLocalOrPrivateHost(effectiveTargetUrl);

  const handleProbeSameOrigin = async () => {
    if (typeof window === 'undefined') return;
    const origin = window.location.origin;
    setProbing(true);
    setProbeMessage(null);
    try {
      const res = await fetch(`${origin}/api/v1/meta`);
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const meta = (await res.json()) as { instance_id?: string; auth_mode?: string };
      setUrlInput(origin);
      setProbeMessage(
        `已检测到同源 Mote 服务（实例 ${String(meta.instance_id ?? '').slice(0, 8)}…，鉴权：${meta.auth_mode ?? 'none'}）`,
      );
    } catch {
      setProbeMessage('未在当前同源地址检测到 Mote 服务端，你可手动填写自建服务 URL。');
    } finally {
      setProbing(false);
    }
  };

  const handleConnect = async () => {
    const trimmed = urlInput.trim();
    if (!trimmed) return;
    setConnecting(true);
    try {
      await connectServer(trimmed, tokenInput.trim() || undefined);
      pushToast({ tone: 'success', title: '已连接同步服务器' });
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '连接失败',
        description: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setConnecting(false);
    }
  };

  const handleExportZip = async () => {
    setExporting(true);
    setExportSummary(null);
    try {
      await services.yjsManager.flushAll();
      const result = await exportWorkspaceToZip(repo, blobStore, { includeTrash });
      const dateStr = new Date().toISOString().slice(0, 10);
      const filename = `mote-backup-${dateStr}.zip`;
      downloadBlobFile(filename, result.zipBytes, 'application/zip');
      const msg = `已导出 ${result.noteCount} 篇笔记与 ${result.blobCount} 个附件（${filename}）`;
      setExportSummary(msg);
      pushToast({ tone: 'success', title: '全库导出完成', description: msg });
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

  const handleCopyDeviceId = () => {
    if (typeof navigator !== 'undefined' && navigator.clipboard) {
      void navigator.clipboard.writeText(deviceId);
    }
    setCopiedDevice(true);
    setTimeout(() => setCopiedDevice(false), 1500);
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-end justify-center bg-black/30 backdrop-blur-[1px] sm:items-center sm:p-4"
      onClick={onClose}
    >
      <div
        role="dialog"
        aria-label="设置"
        data-testid="settings-modal"
        className="flex max-h-[88dvh] w-full max-w-xl flex-col overflow-hidden rounded-t-2xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] shadow-2xl sm:rounded-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        {/* Header */}
        <div className="flex items-center justify-between border-b border-[var(--border-faint)] px-5 py-3.5">
          <div className="flex items-center gap-4">
            <h2 className="text-sm font-semibold text-[var(--text-primary)]">设置</h2>
            <div className="flex items-center gap-1 rounded-lg bg-[var(--bg-subtle)] p-0.5 text-xs">
              {(
                [
                  { id: 'appearance', label: '外观与功能' },
                  { id: 'sync', label: '多端同步' },
                  { id: 'export', label: '数据主权' },
                ] as const
              ).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => setTab(item.id)}
                  className={`rounded-md px-2.5 py-1 transition-colors ${
                    tab === item.id
                      ? 'bg-[var(--bg-paper)] font-medium text-[var(--text-primary)] shadow-2xs'
                      : 'text-[var(--text-muted)] hover:text-[var(--text-primary)]'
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
            className="rounded-md p-1 text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        {/* Body */}
        <div className="flex-1 space-y-5 overflow-y-auto p-5 mote-scroll">
          {tab === 'appearance' && (
            <>
              {/* Theme */}
              <section>
                <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">主题外观</h3>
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
                        className={`flex items-center justify-center gap-1.5 rounded-xl border px-3 py-2.5 text-xs font-medium transition-colors ${
                          active
                            ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                            : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        <Icon className="h-3.5 w-3.5" />
                        {item.label}
                      </button>
                    );
                  })}
                </div>
              </section>

              {/* Font size & Line width */}
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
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
                        className={`rounded-lg border py-1.5 text-xs transition-colors ${
                          prefs.fontSize === opt.id
                            ? 'border-[var(--accent)] bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
                            : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </section>

                <section>
                  <h3 className="mb-2 text-xs font-medium text-[var(--text-secondary)]">阅读行宽</h3>
                  <div className="grid grid-cols-3 gap-1.5">
                    {(
                      [
                        { id: 640, label: '640px' },
                        { id: 720, label: '720px' },
                        { id: 840, label: '840px' },
                      ] as Array<{ id: LineWidthOption; label: string }>
                    ).map((opt) => (
                      <button
                        key={opt.id}
                        type="button"
                        onClick={() => onUpdatePrefs({ lineWidth: opt.id })}
                        className={`rounded-lg border py-1.5 text-xs tabular-nums transition-colors ${
                          prefs.lineWidth === opt.id
                            ? 'border-[var(--accent)] bg-[var(--accent-soft)] font-medium text-[var(--accent)]'
                            : 'border-[var(--border-subtle)] text-[var(--text-secondary)] hover:bg-[var(--bg-hover)]'
                        }`}
                      >
                        {opt.label}
                      </button>
                    ))}
                  </div>
                </section>
              </div>

              {/* Single Optional Database Toggle */}
              <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/50 p-4">
                <div className="flex items-start justify-between gap-3">
                  <div>
                    <div className="flex items-center gap-1.5 text-sm font-medium text-[var(--text-primary)]">
                      <Table2 className="h-4 w-4 text-[var(--accent)]" />
                      <span>单数据表（可选进阶功能）</span>
                    </div>
                    <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                      默认隐藏以保持随手记与目录的纯净。需要用多列结构化属性（如评分、状态、日期）集中管理清单或书影音时再开启。
                    </p>
                  </div>
                  {!workspace.defaultDatabase && (
                    <button
                      type="button"
                      data-testid="settings-enable-db-btn"
                      onClick={async () => {
                        await repo.enableDefaultDatabase();
                        pushToast({ tone: 'success', title: '已启用单数据表' });
                      }}
                      className="shrink-0 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-white hover:opacity-90"
                    >
                      启用数据表
                    </button>
                  )}
                </div>

                {workspace.defaultDatabase && (
                  <div className="mt-3 flex flex-wrap items-center gap-2 border-t border-[var(--border-faint)] pt-3">
                    <input
                      type="text"
                      value={dbNameInput}
                      onChange={(e) => setDbNameInput(e.target.value)}
                      aria-label="数据表名称"
                      className="min-w-[140px] flex-1 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-2.5 py-1.5 text-xs outline-none focus:border-[var(--accent)]"
                    />
                    <button
                      type="button"
                      onClick={async () => {
                        const trimmed = dbNameInput.trim();
                        if (!trimmed) return;
                        await repo.updateDatabase(SYS_DEFAULT_DATABASE_ID, { name: trimmed });
                        pushToast({ tone: 'success', title: `已重命名为「${trimmed}」` });
                      }}
                      className="rounded-lg bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)]"
                    >
                      保存名称
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        onClose();
                        onNavigateDatabase();
                      }}
                      className="rounded-lg bg-[var(--accent-soft)] px-2.5 py-1.5 text-xs font-medium text-[var(--accent)] hover:opacity-90"
                    >
                      打开数据表
                    </button>
                    <button
                      type="button"
                      onClick={async () => {
                        await repo.softDeleteDatabase(SYS_DEFAULT_DATABASE_ID);
                        pushToast({
                          tone: 'info',
                          title: '已隐藏数据表入口',
                          description: '原有条目仍保留在本地库中，随时可重新启用。',
                        });
                      }}
                      className="rounded-lg px-2 py-1.5 text-xs text-[var(--text-muted)] hover:bg-rose-500/10 hover:text-rose-500"
                    >
                      隐藏
                    </button>
                  </div>
                )}
              </section>
            </>
          )}

          {tab === 'sync' && (
            <>
              <div className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/50 p-4">
                <div className="flex items-center justify-between">
                  <div className="flex items-center gap-2 text-sm font-medium text-[var(--text-primary)]">
                    <Cloud className="h-4 w-4 text-[var(--accent)]" />
                    <span>自建同步服务器</span>
                  </div>
                  <span className="text-xs text-[var(--text-muted)]">
                    {isConnected ? '已配置' : '纯本地模式（无需登录）'}
                  </span>
                </div>

                <p className="mt-1 text-xs text-[var(--text-secondary)]">
                  填写你的 Mote Go 单二进制服务端地址即可开启离线优先增量同步与实时 SSE 推送；不填写也可永久离线使用。
                </p>

                <div className="mt-3 space-y-2.5">
                  <div>
                    <label className="mb-1 block text-[11px] font-medium text-[var(--text-muted)]">
                      服务端 URL
                    </label>
                    <div className="flex gap-2">
                      <input
                        type="url"
                        value={urlInput}
                        onChange={(e) => setUrlInput(e.target.value)}
                        placeholder="https://notes.example.com 或 http://localhost:5230"
                        className="min-w-0 flex-1 rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-3 py-1.5 text-xs text-[var(--text-primary)] outline-none focus:border-[var(--accent)]"
                      />
                      <button
                        type="button"
                        onClick={() => void handleProbeSameOrigin()}
                        disabled={probing}
                        className="shrink-0 rounded-lg border border-[var(--border-subtle)] px-2.5 py-1.5 text-xs text-[var(--text-secondary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                      >
                        {probing ? '检测中…' : '检测同源'}
                      </button>
                    </div>
                  </div>

                  {probeMessage && (
                    <p className="text-[11px] text-[var(--text-secondary)]">{probeMessage}</p>
                  )}

                  {(syncStatus.state === 'auth_required' || tokenInput) && (
                    <div>
                      <label className="mb-1 block text-[11px] font-medium text-[var(--text-muted)]">
                        Sync Token（服务端启用鉴权时填写）
                      </label>
                      <input
                        type="password"
                        value={tokenInput}
                        onChange={(e) => setTokenInput(e.target.value)}
                        placeholder="Bearer Token"
                        className="w-full rounded-lg border border-[var(--border-subtle)] bg-[var(--bg-paper)] px-3 py-1.5 text-xs outline-none focus:border-[var(--accent)]"
                      />
                    </div>
                  )}

                  <div className="flex flex-wrap items-center gap-2 pt-1">
                    <button
                      type="button"
                      disabled={!urlInput.trim() || connecting}
                      onClick={() => void handleConnect()}
                      className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--accent)] px-3 py-1.5 text-xs font-medium text-white hover:opacity-90 disabled:opacity-40"
                    >
                      <Cloud className="h-3.5 w-3.5" />
                      {connecting ? '连接中…' : isConnected ? '更新并同步' : '连接并同步'}
                    </button>

                    {isConnected && (
                      <>
                        <button
                          type="button"
                          onClick={() => void triggerSync()}
                          disabled={syncStatus.state === 'syncing'}
                          className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--bg-subtle)] px-3 py-1.5 text-xs font-medium text-[var(--text-primary)] hover:bg-[var(--bg-hover)] disabled:opacity-50"
                        >
                          <RefreshCw
                            className={`h-3.5 w-3.5 ${syncStatus.state === 'syncing' ? 'animate-spin' : ''}`}
                          />
                          立即同步
                        </button>
                        <button
                          type="button"
                          onClick={async () => {
                            await disconnectServer();
                            setUrlInput('');
                            pushToast({ tone: 'info', title: '已断开同步，恢复纯本地模式' });
                          }}
                          className="inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs text-[var(--text-muted)] hover:bg-rose-500/10 hover:text-rose-500"
                        >
                          <Unplug className="h-3.5 w-3.5" />
                          断开
                        </button>
                      </>
                    )}
                  </div>
                </div>
              </div>

              {/* Gentle Security Advisory when auth_mode === "none" on non-private host */}
              {showInsecurePublicWarning && (
                <div
                  data-testid="public-noauth-warning"
                  className="flex items-start gap-2.5 rounded-xl border border-amber-500/30 bg-amber-500/10 p-3.5 text-xs text-amber-800 dark:text-amber-200"
                >
                  <ShieldAlert className="mt-0.5 h-4 w-4 shrink-0 text-amber-500" />
                  <div className="leading-relaxed">
                    <div className="font-medium">安全提示：当前服务端未启用认证（auth_mode=none）</div>
                    <p className="mt-0.5 opacity-90">
                      检测到的同步地址并非 localhost 或私有局域网段。建议将该服务运行在 Tailscale / VPN 内网，或在反向代理层开启访问保护。
                    </p>
                  </div>
                </div>
              )}

              {/* Sync diagnostics */}
              <div className="space-y-2 rounded-xl border border-[var(--border-faint)] p-4 text-xs">
                <div className="flex items-center justify-between">
                  <span className="text-[var(--text-muted)]">同步状态</span>
                  <span className="font-medium text-[var(--text-primary)]">{syncStatus.state}</span>
                </div>
                <div className="flex items-center justify-between">
                  <span className="text-[var(--text-muted)]">待推送变更 / 附件</span>
                  <span className="tabular-nums text-[var(--text-primary)]">
                    {workspace.pendingOutboxCount} / {workspace.pendingBlobCount}
                  </span>
                </div>
                <div className="flex items-center justify-between">
                  <span className="text-[var(--text-muted)]">上次同步</span>
                  <span className="text-[var(--text-primary)]">
                    {syncStatus.lastSyncedAt ? formatFullDateTime(syncStatus.lastSyncedAt) : '尚未同步'}
                  </span>
                </div>
                <div className="flex items-center justify-between gap-2">
                  <span className="text-[var(--text-muted)]">本机设备 ID</span>
                  <button
                    type="button"
                    onClick={handleCopyDeviceId}
                    className="inline-flex items-center gap-1 font-mono text-[11px] text-[var(--text-secondary)] hover:text-[var(--text-primary)]"
                    title="点击复制设备 ID"
                  >
                    <span>{deviceId ? `${deviceId.slice(0, 14)}…` : '初始化中'}</span>
                    {copiedDevice ? (
                      <Check className="h-3 w-3 text-emerald-500" />
                    ) : (
                      <Copy className="h-3 w-3" />
                    )}
                  </button>
                </div>
                {syncStatus.lastError && (
                  <div className="mt-2 flex items-start gap-1.5 rounded-lg bg-amber-500/10 p-2 text-[11px] text-amber-700 dark:text-amber-300">
                    <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                    <span className="break-words">{syncStatus.lastError}</span>
                  </div>
                )}
              </div>
            </>
          )}

          {tab === 'export' && (
            <section className="rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-sidebar)]/50 p-4">
              <h3 className="text-sm font-medium text-[var(--text-primary)]">
                导出全库 Markdown + 附件 (.zip)
              </h3>
              <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
                随时将你的全部随手记、多级目录树（还原为真实嵌套文件夹）、数据表（含完整 YAML Frontmatter 属性）与所有本地图片附件打包导出为标准 Markdown 压缩包，零厂商锁定。
              </p>

              <label className="mt-3 flex items-center gap-2 text-xs text-[var(--text-secondary)]">
                <input
                  type="checkbox"
                  checked={includeTrash}
                  onChange={(e) => setIncludeTrash(e.target.checked)}
                  className="rounded border-[var(--border-subtle)]"
                />
                <span>同时包含回收站中的笔记</span>
              </label>

              <div className="mt-4 flex items-center gap-3">
                <button
                  type="button"
                  disabled={exporting}
                  onClick={() => void handleExportZip()}
                  data-testid="export-zip-btn"
                  className="inline-flex items-center gap-1.5 rounded-lg bg-[var(--text-primary)] px-3.5 py-2 text-xs font-medium text-[var(--bg-paper)] transition-opacity hover:opacity-90 disabled:opacity-50"
                >
                  <Download className="h-3.5 w-3.5" />
                  {exporting ? '正在打包…' : '一键导出 .zip'}
                </button>
                <span className="text-xs text-[var(--text-muted)]">
                  当前共 {workspace.counts.all} 篇笔记
                </span>
              </div>

              {exportSummary && (
                <p className="mt-3 text-xs text-emerald-600 dark:text-emerald-400">
                  {exportSummary}
                </p>
              )}
            </section>
          )}
        </div>
      </div>
    </div>
  );
}
