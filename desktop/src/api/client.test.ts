import { afterEach, describe, expect, it, vi } from 'vitest';
import { MoteApiClient } from './client';

const SHA = 'a'.repeat(64);

describe('MoteApiClient blob URLs and SSE reconnects', () => {
  const origES = globalThis.EventSource;
  afterEach(() => {
    (globalThis as { EventSource?: unknown }).EventSource = origES;
  });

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

  it('invokes onEvent for SSE messages and fires onReconnect only on subsequent opens', () => {
    const instances: Array<{
      onopen: (() => void) | null;
      onmessage: ((e: MessageEvent<string>) => void) | null;
      listeners: Record<string, ((e: MessageEvent<string>) => void)[]>;
      closed: boolean;
    }> = [];
    class FakeES {
      onopen: (() => void) | null = null;
      onmessage: ((e: MessageEvent<string>) => void) | null = null;
      listeners: Record<string, ((e: MessageEvent<string>) => void)[]> = {};
      closed = false;
      constructor(_url: string) {
        instances.push(this);
      }
      addEventListener(type: string, fn: (e: MessageEvent<string>) => void) {
        (this.listeners[type] ||= []).push(fn);
      }
      close() {
        this.closed = true;
      }
    }
    (globalThis as { EventSource?: unknown }).EventSource = FakeES;

    const events: unknown[] = [];
    const onReconnect = vi.fn();
    const api = new MoteApiClient('http://127.0.0.1:5230');
    const unsub = api.subscribeEvents((ev) => events.push(ev), { onReconnect });

    expect(instances).toHaveLength(1);
    const es = instances[0];
    es.onopen?.();
    expect(onReconnect).not.toHaveBeenCalled();

    es.listeners.change?.[0]?.({ data: JSON.stringify({ entity: 'note', id: 'n1', action: 'update' }) } as MessageEvent<string>);
    expect(events).toEqual([{ entity: 'note', id: 'n1', action: 'update' }]);

    es.onopen?.();
    expect(onReconnect).toHaveBeenCalledTimes(1);

    unsub();
    expect(es.closed).toBe(true);
  });
});
