import { protocol, net } from 'electron';
import fs from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

export const APP_SCHEME = 'mote-app';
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
      },
    },
  ]);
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
    if (!target.startsWith(normalizedRoot) || !fs.existsSync(target) || fs.statSync(target).isDirectory()) {
      target = path.join(normalizedRoot, 'index.html');
    }
    const ext = path.extname(target).toLowerCase();
    const mime = MIME_MAP[ext] ?? 'application/octet-stream';
    const resp = await net.fetch(pathToFileURL(target).toString());
    return new Response(resp.body, {
      status: resp.status,
      headers: {
        'Content-Type': mime,
        'Cache-Control': ext === '.html' ? 'no-cache' : 'public, max-age=31536000, immutable',
      },
    });
  });
}
