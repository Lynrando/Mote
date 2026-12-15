import { ChildProcess, spawn } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import readline from 'node:readline';

export interface SidecarReadyInfo {
  ready: boolean;
  url: string;
  addr: string;
  pid: number;
  data_dir: string;
  version: string;
}

export interface SidecarStartOptions {
  binaryPath: string;
  dataDir?: string;
  addr?: string;
  sessionToken?: string;
  corsOrigins?: string[];
  extraArgs?: string[];
  onLog?: (line: string) => void;
  onExit?: (code: number | null, signal: NodeJS.Signals | null) => void;
}

export function resolveSidecarBinaryPath(isPackaged: boolean, resourcesPath: string, appPath: string): string {
  const exeName = process.platform === 'win32' ? 'mote-sidecar.exe' : 'mote-sidecar';
  const candidates = isPackaged
    ? [
        path.join(resourcesPath, 'bin', exeName),
        path.join(resourcesPath, exeName),
      ]
    : [
        path.join(appPath, '..', 'bin', exeName),
        path.join(process.cwd(), '..', 'bin', exeName),
        path.join(process.cwd(), 'bin', exeName),
        path.join(resourcesPath, 'bin', exeName),
      ];

  for (const p of candidates) {
    if (fs.existsSync(p)) {
      return p;
    }
  }
  throw new Error(`Mote Go sidecar binary not found. Searched: ${candidates.join(', ')}`);
}

export class GoSidecar {
  private proc: ChildProcess | null = null;
  private info: SidecarReadyInfo | null = null;
  private stopping = false;
  private currentOptions: SidecarStartOptions | null = null;
  private startedAt = 0;
  private readyDurationMs = 0;

  get readyInfo(): SidecarReadyInfo | null {
    return this.info;
  }

  get bootMs(): number {
    return this.readyDurationMs;
  }

  get pid(): number | null {
    return this.proc?.pid ?? this.info?.pid ?? null;
  }

  async start(opts: SidecarStartOptions): Promise<SidecarReadyInfo> {
    await this.stop();
    this.stopping = false;
    this.currentOptions = opts;
    this.startedAt = performance.now();

    const args = ['serve', '--sidecar'];
    if (opts.dataDir) {
      args.push('--data', opts.dataDir);
    }
    if (opts.addr) {
      args.push('--addr', opts.addr);
    }
    if (opts.extraArgs?.length) {
      args.push(...opts.extraArgs);
    }

    const cors = opts.corsOrigins?.length
      ? opts.corsOrigins.join(',')
      : 'mote-app://local,http://127.0.0.1:5173,http://localhost:5173';

    const env: NodeJS.ProcessEnv = {
      ...process.env,
      MOTE_LOW_MEMORY: '1',
      MOTE_CORS_ORIGINS: cors,
      GOGC: '35',
      GOMEMLIMIT: '36MiB',
      ...(opts.sessionToken ? { MOTE_SESSION_TOKEN: opts.sessionToken } : {}),
      ...(process.env.MOTE_E2E || process.env.MOTE_BENCH_OUT ? { MOTE_NO_UPDATE_CHECK: '1' } : {}),
    };

    const child = spawn(opts.binaryPath, args, {
      stdio: ['pipe', 'pipe', 'pipe'],
      env,
      windowsHide: true,
    });
    this.proc = child;

    const stderrLines: string[] = [];
    if (child.stderr) {
      const rlErr = readline.createInterface({ input: child.stderr });
      rlErr.on('line', (line) => {
        if (stderrLines.length < 40) stderrLines.push(line);
        opts.onLog?.(line);
      });
    }

    return new Promise<SidecarReadyInfo>((resolve, reject) => {
      let settled = false;
      const timer = setTimeout(() => {
        if (!settled) {
          settled = true;
          this.stop().catch(() => {});
          reject(new Error(`Go sidecar timed out after 15s.\n${stderrLines.join('\n')}`));
        }
      }, 15_000);

      if (child.stdout) {
        const rlOut = readline.createInterface({ input: child.stdout });
        rlOut.on('line', (line) => {
          const trimmed = line.trim();
          if (!trimmed.startsWith('{')) return;
          try {
            const parsed = JSON.parse(trimmed) as SidecarReadyInfo;
            if (parsed.ready && parsed.url && !settled) {
              settled = true;
              clearTimeout(timer);
              this.info = parsed;
              this.readyDurationMs = Math.round(performance.now() - this.startedAt);
              resolve(parsed);
            }
          } catch {
            // ignore non-JSON output
          }
        });
      }

      child.once('error', (err) => {
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          reject(err);
        }
      });

      child.once('exit', (code, signal) => {
        const wasStopping = this.stopping;
        this.proc = null;
        if (!settled) {
          settled = true;
          clearTimeout(timer);
          reject(new Error(`Go sidecar exited early (code=${code}, signal=${signal}):\n${stderrLines.join('\n')}`));
          return;
        }
        if (!wasStopping) {
          opts.onExit?.(code, signal);
        }
      });
    });
  }

  async switchVault(dataDir: string): Promise<SidecarReadyInfo> {
    if (!this.currentOptions) {
      throw new Error('Sidecar has not been started yet');
    }
    return this.start({
      ...this.currentOptions,
      dataDir,
    });
  }

  async stop(): Promise<void> {
    this.stopping = true;
    const child = this.proc;
    this.proc = null;
    this.info = null;
    if (!child || child.killed) return;

    return new Promise<void>((resolve) => {
      let done = false;
      const finish = () => {
        if (done) return;
        done = true;
        clearTimeout(killTimer);
        resolve();
      };
      child.once('exit', finish);

      // Closing stdin triggers the Go sidecar's instant clean shutdown watchdog.
      try {
        child.stdin?.end();
      } catch {
        // ignore
      }
      try {
        child.kill('SIGTERM');
      } catch {
        // ignore
      }

      const killTimer = setTimeout(() => {
        try {
          child.kill('SIGKILL');
        } catch {
          // ignore
        }
        finish();
      }, 2500);
    });
  }
}
