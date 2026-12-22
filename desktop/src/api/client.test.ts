import { describe, expect, it } from 'vitest';
import { MoteApiClient } from './client';

const SHA = 'a'.repeat(64);

describe('MoteApiClient blob URLs', () => {
  it('builds clean blobUrl and retryBlobUrl without token and snaps thumb widths to backend whitelist', () => {
    const api = new MoteApiClient('http://127.0.0.1:5230');
    expect(api.blobUrl(SHA)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}`);
    expect(api.blobUrl(SHA, 240)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w400`);
    expect(api.blobUrl(SHA, 320)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w400`);
    expect(api.blobUrl(SHA, 400)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w400`);
    expect(api.blobUrl(SHA, 640)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w800`);
    expect(api.retryBlobUrl(SHA, 1)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?r=1`);
    expect(api.retryBlobUrl(SHA, 2, 400)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w400&r=2`);
  });

  it('preserves existing query parameters on retryBlobUrl when token is set', () => {
    const api = new MoteApiClient('http://127.0.0.1:5230', 'secret-tok');
    expect(api.blobUrl(SHA)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?token=secret-tok`);
    expect(api.retryBlobUrl(SHA, 1)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?token=secret-tok&r=1`);
    expect(api.retryBlobUrl(SHA, 3, 400)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?thumb=w400&token=secret-tok&r=3`);
    expect(api.retryBlobUrl(SHA, 0)).toBe(`http://127.0.0.1:5230/api/v1/blobs/${SHA}?token=secret-tok`);
  });
});
