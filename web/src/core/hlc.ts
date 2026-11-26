/**
 * Hybrid Logical Clock (HLC) for total-order deterministic LWW conflict resolution.
 *
 * Format: <13-digit zero-padded UTC ms>-<4-digit lowercase hex counter>-<8-char lowercase hex device_id prefix>
 * Example: 1764201600000-0001-019a3f2c
 *
 * Fixed-width ASCII representation makes standard lexicographic comparison exact.
 */

export interface ParsedHlc {
  ms: number;
  counter: number;
  node: string;
}

const HLC_REGEX = /^(\d{13})-([0-9a-f]{4})-([0-9a-f]{8})$/;
const MAX_COUNTER = 0xffff;

export function deviceNodePrefix(deviceId: string): string {
  const hexOnly = deviceId.replace(/-/g, '').toLowerCase().replace(/[^0-9a-f]/g, '');
  return hexOnly.slice(0, 8).padEnd(8, '0');
}

export function formatHlc(ms: number, counter: number, node: string): string {
  const safeMs = Math.max(0, Math.floor(ms));
  const safeCounter = Math.max(0, Math.min(MAX_COUNTER, Math.floor(counter)));
  const safeNode = deviceNodePrefix(node);
  return `${String(safeMs).padStart(13, '0')}-${safeCounter.toString(16).padStart(4, '0')}-${safeNode}`;
}

export function parseHlc(hlc: string): ParsedHlc | null {
  const m = HLC_REGEX.exec(hlc);
  if (!m) return null;
  return {
    ms: Number(m[1]!),
    counter: parseInt(m[2]!, 16),
    node: m[3]!,
  };
}

export function isValidHlc(hlc: string): boolean {
  return HLC_REGEX.test(hlc);
}

/**
 * Total lexicographic comparison of HLC strings.
 * Empty strings sort before any valid HLC.
 */
export function compareHlc(a: string | null | undefined, b: string | null | undefined): number {
  const sa = a ?? '';
  const sb = b ?? '';
  if (sa === sb) return 0;
  return sa < sb ? -1 : 1;
}

export function maxHlc(a: string | null | undefined, b: string | null | undefined): string {
  const sa = a ?? '';
  const sb = b ?? '';
  return compareHlc(sa, sb) >= 0 ? sa : sb;
}

/**
 * Returns an HLC strictly greater than both `a` and `b` by incrementing the logical counter
 * of max(a, b) (carrying into ms+1 on 0xffff overflow).
 */
export function maxHlcPlusOne(
  a: string | null | undefined,
  b: string | null | undefined,
  nodeId?: string,
  nowMs: number = Date.now(),
): string {
  const highest = maxHlc(a, b);
  const parsed = parseHlc(highest);
  if (!parsed) {
    return formatHlc(nowMs, 1, nodeId ?? '00000000');
  }
  const node = nodeId ? deviceNodePrefix(nodeId) : parsed.node;
  if (parsed.counter < MAX_COUNTER) {
    return formatHlc(parsed.ms, parsed.counter + 1, node);
  }
  return formatHlc(parsed.ms + 1, 0, node);
}

export class HybridLogicalClock {
  private ms: number;
  private counter: number;
  private readonly node: string;
  private readonly nowFn: () => number;

  constructor(deviceId: string, initialState?: string | null, nowFn: () => number = () => Date.now()) {
    this.node = deviceNodePrefix(deviceId);
    this.nowFn = nowFn;
    const parsed = initialState ? parseHlc(initialState) : null;
    if (parsed) {
      this.ms = parsed.ms;
      this.counter = parsed.counter;
    } else {
      this.ms = 0;
      this.counter = 0;
    }
  }

  getNode(): string {
    return this.node;
  }

  current(): string {
    return formatHlc(this.ms, this.counter, this.node);
  }

  serialize(): string {
    return this.current();
  }

  tick(): string {
    const pt = Math.floor(this.nowFn());
    if (pt > this.ms) {
      this.ms = pt;
      this.counter = 0;
    } else {
      this.counter += 1;
      if (this.counter > MAX_COUNTER) {
        this.ms += 1;
        this.counter = 0;
      }
    }
    return this.current();
  }

  receive(remoteHlc: string): string {
    const remote = parseHlc(remoteHlc);
    if (!remote) {
      return this.tick();
    }

    const pt = Math.floor(this.nowFn());
    let nextMs = Math.max(pt, this.ms, remote.ms);
    let nextCounter: number;

    if (nextMs === this.ms && nextMs === remote.ms) {
      nextCounter = Math.max(this.counter, remote.counter) + 1;
    } else if (nextMs === this.ms) {
      nextCounter = this.counter + 1;
    } else if (nextMs === remote.ms) {
      nextCounter = remote.counter + 1;
    } else {
      nextCounter = 0;
    }

    if (nextCounter > MAX_COUNTER) {
      nextMs += 1;
      nextCounter = 0;
    }

    this.ms = nextMs;
    this.counter = nextCounter;
    return this.current();
  }
}
