import { protocol, net } from 'electron';
import fs from 'node:fs';
import path from 'node:path';

export const APP_SCHEME = 'mote-app';
export const ASSET_SCHEME = 'mote-asset';
export const APP_ORIGIN = `${APP_SCHEME}://local`;

const MIME_MAP: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'application/javascript; charset=utf-8',
  '.mjs': 'application/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.json': 'application/json; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.woff2': 'font/woff2',
  '.ico': 'image/x-icon',
};

export function registerAppSchemePrivileges(): void {
  protocol.registerSchemesAsPrivileged([
    {
      scheme: APP_SCHEME,
      privileges: {
        standard: true,
        secure: true,
        supportFetchAPI: true,
        corsEnabled: true,
        stream: true,
        codeCache: true,
      },
    },
    {
      scheme: ASSET_SCHEME,
      privileges: {
        standard: true,
        secure: true,
        supportFetchAPI: true,
        corsEnabled: true,
        stream: true,
      },
    },
  ]);
}

export function mountAssetProtocol(getApiBaseUrl: () => string, getApiToken?: () => string): void {
  protocol.handle(ASSET_SCHEME, async (request) => {
    const u = new URL(request.url);
    const host = (u.hostname || '').trim();
    const segs = decodeURIComponent(u.pathname || '')
      .split('/')
      .filter(Boolean);
    const rawHash = host && host !== 'blobs' && host !== 'assets' && host !== 'local' ? host : segs[segs.length - 1] || '';
    const hash = rawHash.replace(/[^a-fA-F0-9]/g, '');
    if (!hash || hash.length < 16) {
      return new Response('Not found', { status: 404 });
    }
    const base = getApiBaseUrl().replace(/\/+$/, '');
    const qs = u.search || '';
    const token = getApiToken?.() ?? '';
    const resp = await net.fetch(`${base}/api/v1/blobs/${encodeURIComponent(hash)}${qs}`, {
      headers: token ? { 'X-Mote-Token': token } : undefined,
    });
    return new Response(resp.body, {
      status: resp.status,
      headers: {
        'Content-Type': resp.headers.get('content-type') || 'application/octet-stream',
        'Cache-Control': 'public, max-age=31536000, immutable',
        'Access-Control-Allow-Origin': '*',
      },
    });
  });
}

export function mountAppStaticProtocol(distDir: string): void {
  const normalizedRoot = path.resolve(distDir);

  protocol.handle(APP_SCHEME, async (request) => {
    const u = new URL(request.url);
    let relPath = decodeURIComponent(u.pathname || '/');
    if (relPath === '/' || relPath === '') {
      relPath = '/index.html';
    }
    const candidate = path.resolve(normalizedRoot, `.${relPath}`);
    let target = candidate;
    if (!target.startsWith(normalizedRoot)) {
      target = path.join(normalizedRoot, 'index.html');
    } else {
      try {
        const st = await fs.promises.stat(target);
        if (!st.isFile()) {
          target = path.join(normalizedRoot, 'index.html');
        }
      } catch {
        target = path.join(normalizedRoot, 'index.html');
      }
    }
    const ext = path.extname(target).toLowerCase();
    const mime = MIME_MAP[ext] ?? 'application/octet-stream';
    try {
      const body = await fs.promises.readFile(target);
      return new Response(body, {
        status: 200,
        headers: {
          'Content-Type': mime,
          'Cache-Control': ext === '.html' ? 'no-cache' : 'public, max-age=31536000, immutable',
        },
      });
    } catch {
      return new Response('Not found', { status: 404 });
    }
  });
}
