import { AlertTriangle, Cloud, CloudOff, RefreshCw, Settings2 } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useMote } from '../hooks/moteContext';
import { formatRelativeTime } from './ui/utils';

interface SyncIndicatorProps {
  pendingOutboxCount: number;
  pendingBlobCount: number;
  onOpenSyncSettings: () => void;
  align?: 'left' | 'right';
  placement?: 'top' | 'bottom';
  compact?: boolean;
  popoverClassName?: string;
}

export function SyncIndicator({
  pendingOutboxCount,
  pendingBlobCount,
  onOpenSyncSettings,
  align = 'left',
  placement = 'top',
  compact = false,
  popoverClassName = '',
}: SyncIndicatorProps) {
  const { syncStatus, isConnected, serverUrl, triggerSync } = useMote();
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  const totalPending = Math.max(
    pendingOutboxCount + pendingBlobCount,
    syncStatus.pendingOutboxCount + syncStatus.pendingBlobCount,
  );

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    return () => document.removeEventListener('mousedown', onPointerDown);
  }, [open]);

  let dotClass = 'bg-stone-400';
  let statusTitle = '纯本地运行（未连接同步）';
  let showPendingCount = false;

  if (syncStatus.state === 'syncing') {
    dotClass = 'bg-blue-500 mote-sync-breathe';
    statusTitle = '正在同步…';
  } else if (
    syncStatus.state === 'error' ||
    syncStatus.state === 'instance_conflict' ||
    syncStatus.state === 'auth_required'
  ) {
    dotClass = 'bg-amber-500';
    statusTitle =
      syncStatus.state === 'instance_conflict'
        ? '检测到服务端实例变更'
        : syncStatus.state === 'auth_required'
          ? '需要认证令牌'
          : '同步异常';
    showPendingCount = totalPending > 0;
  } else if (isConnected && syncStatus.state === 'idle' && totalPending === 0) {
    dotClass = 'bg-emerald-500';
    statusTitle = '已同步';
  } else if (isConnected && syncStatus.state === 'offline') {
    dotClass = 'bg-stone-400';
    statusTitle = '离线 · 本地已安全保存';
    showPendingCount = totalPending > 0;
  } else {
    dotClass = 'bg-stone-400/80';
    statusTitle = isConnected ? '待同步' : '离线本地已存';
    showPendingCount = isConnected && totalPending > 0;
  }

  return (
    <div ref={rootRef} className="relative inline-flex items-center">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        aria-label={`同步状态：${statusTitle}`}
        title={statusTitle}
        data-testid="sync-indicator-btn"
        className="inline-flex items-center gap-1.5 rounded-md px-1.5 py-1 text-xs text-[var(--text-muted)] transition-colors hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
      >
        <span
          className={`inline-block h-[6px] w-[6px] shrink-0 rounded-full transition-colors ${dotClass}`}
        />
        {showPendingCount && (
          <span className="tabular-nums text-[11px] font-medium text-[var(--text-muted)]">
            {totalPending}
          </span>
        )}
        {!compact && !showPendingCount && (
          <span className="hidden text-[11px] sm:inline">
            {syncStatus.state === 'syncing'
              ? '同步中'
              : isConnected && syncStatus.state === 'idle'
                ? '已同步'
                : syncStatus.state === 'error' || syncStatus.state === 'instance_conflict'
                  ? '同步异常'
                  : '本地'}
          </span>
        )}
      </button>

      {open && (
        <div
          data-testid="sync-indicator-popover"
          data-placement={placement}
          data-align={align}
          className={`absolute z-50 w-64 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-3.5 shadow-lg ${
            placement === 'bottom' ? 'top-full mt-2' : 'bottom-full mb-2'
          } ${align === 'right' ? 'right-0' : 'left-0'} ${popoverClassName}`.trim()}
        >
          <div className="flex items-start justify-between gap-2">
            <div className="flex items-center gap-2">
              {syncStatus.state === 'error' || syncStatus.state === 'instance_conflict' ? (
                <AlertTriangle className="h-4 w-4 shrink-0 text-amber-500" />
              ) : isConnected ? (
                <Cloud className="h-4 w-4 shrink-0 text-emerald-500" />
              ) : (
                <CloudOff className="h-4 w-4 shrink-0 text-[var(--text-muted)]" />
              )}
              <div>
                <div className="text-xs font-medium text-[var(--text-primary)]">{statusTitle}</div>
                <div className="mt-0.5 text-[11px] text-[var(--text-muted)]">
                  {isConnected ? serverUrl || '同源服务器' : '数据全部安全保存在本机 IndexedDB'}
                </div>
              </div>
            </div>
          </div>

          <div className="mt-3 space-y-1.5 rounded-lg bg-[var(--bg-subtle)] px-2.5 py-2 text-[11px] text-[var(--text-secondary)]">
            <div className="flex items-center justify-between">
              <span>待同步变更</span>
              <span className="tabular-nums font-medium">{totalPending} 条</span>
            </div>
            <div className="flex items-center justify-between">
              <span>上次同步</span>
              <span>
                {syncStatus.lastSyncedAt ? formatRelativeTime(syncStatus.lastSyncedAt) : '尚未同步'}
              </span>
            </div>
            {syncStatus.lastError && (
              <div className="mt-1 rounded bg-amber-500/10 px-2 py-1 text-[11px] text-amber-700 dark:text-amber-300 break-words">
                {syncStatus.lastError}
              </div>
            )}
          </div>

          <div className="mt-3 flex items-center gap-2">
            {isConnected && (
              <button
                type="button"
                onClick={() => {
                  void triggerSync();
                }}
                disabled={syncStatus.state === 'syncing'}
                className="flex flex-1 items-center justify-center gap-1.5 rounded-lg bg-[var(--bg-subtle)] px-2.5 py-1.5 text-xs font-medium text-[var(--text-primary)] transition-colors hover:bg-[var(--bg-hover)] disabled:opacity-50"
              >
                <RefreshCw
                  className={`h-3.5 w-3.5 ${syncStatus.state === 'syncing' ? 'animate-spin' : ''}`}
                />
                立即同步
              </button>
            )}
            <button
              type="button"
              onClick={() => {
                setOpen(false);
                onOpenSyncSettings();
              }}
              className="flex flex-1 items-center justify-center gap-1.5 rounded-lg bg-[var(--accent)] px-2.5 py-1.5 text-xs font-medium text-white transition-opacity hover:opacity-90"
            >
              <Settings2 className="h-3.5 w-3.5" />
              {isConnected ? '同步设置' : '连接服务器'}
            </button>
          </div>
        </div>
      )}
    </div>
  );
}
