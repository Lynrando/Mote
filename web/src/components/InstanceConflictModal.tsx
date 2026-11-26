import { AlertTriangle, Download, GitMerge, X } from 'lucide-react';
import { useState } from 'react';
import { exportWorkspaceToZip } from '../export';
import { useMote } from '../hooks/moteContext';
import type { InstanceConflictInfo } from '../sync';
import { downloadBlobFile } from './ui/utils';

interface InstanceConflictModalProps {
  conflict: InstanceConflictInfo | null;
  onResolved: () => void;
}

export function InstanceConflictModal({ conflict, onResolved }: InstanceConflictModalProps) {
  const { services, pushToast } = useMote();
  const [busy, setBusy] = useState<'merge' | 'replace' | null>(null);

  if (!conflict) return null;

  const handleMerge = async () => {
    setBusy('merge');
    try {
      await services.syncEngine.resolveInstanceConflict('merge');
      pushToast({ tone: 'success', title: '已将本地数据合并至新服务端' });
      onResolved();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '合并失败',
        description: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(null);
    }
  };

  const handleExportAndReplace = async () => {
    setBusy('replace');
    try {
      await services.yjsManager.flushAll();
      const exported = await exportWorkspaceToZip(services.repo, services.blobStore, {
        includeTrash: true,
      });
      const dateStr = new Date().toISOString().slice(0, 10);
      downloadBlobFile(
        `mote-pre-replace-backup-${dateStr}.zip`,
        exported.zipBytes,
        'application/zip',
      );
      await services.syncEngine.resolveInstanceConflict('replace_with_remote');
      pushToast({
        tone: 'success',
        title: '已导出本地备份并以新服务端数据覆盖',
      });
      onResolved();
    } catch (err) {
      pushToast({
        tone: 'error',
        title: '覆盖操作失败',
        description: err instanceof Error ? err.message : String(err),
      });
    } finally {
      setBusy(null);
    }
  };

  const handleCancel = async () => {
    await services.syncEngine.resolveInstanceConflict('cancel');
    onResolved();
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4 backdrop-blur-[1px]">
      <div
        role="dialog"
        aria-label="服务端实例指纹变更"
        data-testid="instance-conflict-modal"
        className="w-full max-w-md rounded-2xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] p-5 shadow-2xl"
      >
        <div className="flex items-start gap-3">
          <div className="flex h-9 w-9 shrink-0 items-center justify-center rounded-xl bg-amber-500/15 text-amber-500">
            <AlertTriangle className="h-5 w-5" />
          </div>
          <div>
            <h3 className="text-sm font-semibold text-[var(--text-primary)]">
              检测到服务端实例已变更
            </h3>
            <p className="mt-1 text-xs leading-relaxed text-[var(--text-secondary)]">
              当前同步地址返回了新的服务端实例指纹（可能是重建了服务端或切换了新库）。为防止意外覆盖数据，同步已暂停，请选择处理方式：
            </p>
          </div>
        </div>

        <div className="mt-3 space-y-1 rounded-xl bg-[var(--bg-subtle)] p-3 font-mono text-[11px] text-[var(--text-secondary)]">
          <div className="flex justify-between gap-2">
            <span className="text-[var(--text-muted)]">原绑定实例:</span>
            <span className="truncate">{conflict.localInstanceId}</span>
          </div>
          <div className="flex justify-between gap-2">
            <span className="text-[var(--text-muted)]">新服务端实例:</span>
            <span className="truncate">{conflict.remoteInstanceId}</span>
          </div>
        </div>

        <div className="mt-4 space-y-2">
          <button
            type="button"
            disabled={busy !== null}
            onClick={() => void handleMerge()}
            className="flex w-full items-center gap-2.5 rounded-xl border border-[var(--accent)] bg-[var(--accent-soft)] px-3.5 py-2.5 text-left text-xs transition-opacity hover:opacity-90 disabled:opacity-50"
          >
            <GitMerge className="h-4 w-4 shrink-0 text-[var(--accent)]" />
            <div>
              <div className="font-semibold text-[var(--accent)]">
                {busy === 'merge' ? '正在无损合并…' : '合并本地数据到新服务端（推荐）'}
              </div>
              <div className="text-[11px] text-[var(--text-secondary)]">
                保留本地与新服务端的全部笔记与目录，按 CRDT + HLC 自动无损合并。
              </div>
            </div>
          </button>

          <button
            type="button"
            disabled={busy !== null}
            onClick={() => void handleExportAndReplace()}
            className="flex w-full items-center gap-2.5 rounded-xl border border-[var(--border-subtle)] px-3.5 py-2.5 text-left text-xs transition-colors hover:bg-[var(--bg-hover)] disabled:opacity-50"
          >
            <Download className="h-4 w-4 shrink-0 text-amber-500" />
            <div>
              <div className="font-medium text-[var(--text-primary)]">
                {busy === 'replace' ? '正在备份并覆盖…' : '导出 .zip 备份后以新服务端覆盖本地'}
              </div>
              <div className="text-[11px] text-[var(--text-muted)]">
                先自动下载本地完整 Markdown 压缩包，再拉取新服务端全量数据。
              </div>
            </div>
          </button>

          <button
            type="button"
            disabled={busy !== null}
            onClick={() => void handleCancel()}
            className="flex w-full items-center justify-center gap-1.5 rounded-xl px-3 py-2 text-xs text-[var(--text-muted)] hover:bg-[var(--bg-hover)] hover:text-[var(--text-primary)]"
          >
            <X className="h-3.5 w-3.5" />
            取消（保持暂停同步）
          </button>
        </div>
      </div>
    </div>
  );
}
