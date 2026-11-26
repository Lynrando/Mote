/**
 * In-memory transient preview URL cache keyed by CAS SHA-256 hash.
 * Ensures 0ms flicker-free rendering after paste/drop without EVER persisting `blob:` URLs into Yjs.
 */
const previewUrlMap = new Map<string, string>();
const localStatusMap = new Map<string, 'local' | 'synced'>();

export function cacheBlobPreviewUrl(
  sha256: string,
  objectUrl: string,
  status: 'local' | 'synced' = 'local',
): void {
  const key = sha256.trim().toLowerCase();
  if (!key || !objectUrl) return;
  previewUrlMap.set(key, objectUrl);
  localStatusMap.set(key, status);
}

export function getCachedBlobPreviewUrl(sha256: string): string | null {
  const key = sha256.trim().toLowerCase();
  if (!key) return null;
  return previewUrlMap.get(key) ?? null;
}

export function getCachedBlobStatus(sha256: string): 'local' | 'synced' | null {
  const key = sha256.trim().toLowerCase();
  if (!key) return null;
  return localStatusMap.get(key) ?? null;
}

export function createTransientObjectUrl(file: Blob): string {
  if (typeof URL !== 'undefined' && typeof URL.createObjectURL === 'function') {
    try {
      return URL.createObjectURL(file);
    } catch {
      return '';
    }
  }
  return '';
}

export function revokeTransientObjectUrl(url: string): void {
  if (url && typeof URL !== 'undefined' && typeof URL.revokeObjectURL === 'function') {
    try {
      URL.revokeObjectURL(url);
    } catch {
      // ignore in restricted environments
    }
  }
}

export function formatFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B';
  if (bytes < 1024) return `${Math.round(bytes)} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let value = bytes / 1024;
  let unitIdx = 0;
  while (value >= 1024 && unitIdx < units.length - 1) {
    value /= 1024;
    unitIdx += 1;
  }
  return `${value >= 10 ? value.toFixed(1) : value.toFixed(2)} ${units[unitIdx]}`;
}

export async function readImageDimensions(
  file: Blob,
  existingObjectUrl?: string,
): Promise<{ width: number; height: number } | null> {
  if (typeof Image === 'undefined') return null;
  const ownUrl = existingObjectUrl ? '' : createTransientObjectUrl(file);
  const src = existingObjectUrl || ownUrl;
  if (!src) return null;

  return new Promise((resolve) => {
    const img = new Image();
    const timer = setTimeout(() => {
      if (ownUrl) revokeTransientObjectUrl(ownUrl);
      resolve(null);
    }, 250);

    img.onload = () => {
      clearTimeout(timer);
      const w = img.naturalWidth || 0;
      const h = img.naturalHeight || 0;
      if (ownUrl) revokeTransientObjectUrl(ownUrl);
      resolve(w > 0 && h > 0 ? { width: w, height: h } : null);
    };
    img.onerror = () => {
      clearTimeout(timer);
      if (ownUrl) revokeTransientObjectUrl(ownUrl);
      resolve(null);
    };
    img.src = src;
  });
}
