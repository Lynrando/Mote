#!/usr/bin/env node
import { execFileSync, spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(__dirname, '..');
const sidecarBin = path.join(repoRoot, 'bin', 'mote-sidecar');
const electronAppDir = path.join(repoRoot, 'desktop', 'release', 'mac-arm64', 'Mote.app');
const electronExe = path.join(electronAppDir, 'Contents', 'MacOS', 'Mote');
const mygoBaselineBin = '/tmp/mote-mygo-baseline';

function dirSizeBytes(target) {
  if (!fs.existsSync(target)) return 0;
  const st = fs.lstatSync(target);
  if (st.isSymbolicLink()) return 0;
  if (!st.isDirectory()) return st.size;
  let total = 0;
  for (const name of fs.readdirSync(target)) {
    total += dirSizeBytes(path.join(target, name));
  }
  return total;
}

function fmtMB(bytes) {
  return Number((bytes / (1024 * 1024)).toFixed(2));
}

function readProcTreeRssMB(rootPid) {
  try {
    const out = execFileSync('ps', ['-axo', 'pid=,ppid=,rss=,comm='], { encoding: 'utf8' });
    const procs = [];
    for (const line of out.trim().split('\n')) {
      const m = /^\s*(\d+)\s+(\d+)\s+(\d+)\s+(.*)$/.exec(line);
      if (m) procs.push({ pid: Number(m[1]), ppid: Number(m[2]), rssKB: Number(m[3]), comm: m[4].trim() });
    }
    const visited = new Set([rootPid]);
    let changed = true;
    while (changed) {
      changed = false;
      for (const p of procs) {
        if (!visited.has(p.pid) && visited.has(p.ppid)) {
          visited.add(p.pid);
          changed = true;
        }
      }
    }
    let totalKB = 0;
    const matched = [];
    for (const p of procs) {
      if (visited.has(p.pid)) {
        totalKB += p.rssKB;
        matched.push({ pid: p.pid, rssMB: Number((p.rssKB / 1024).toFixed(2)), comm: p.comm });
      }
    }
    return { totalMB: Number((totalKB / 1024).toFixed(2)), count: matched.length, processes: matched };
  } catch {
    return { totalMB: 0, count: 0, processes: [] };
  }
}

function sleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

async function seedBenchVault(vaultDir) {
  console.log(`[bench] Seeding deterministic stress vault at ${vaultDir}...`);
  fs.rmSync(vaultDir, { recursive: true, force: true });
  fs.mkdirSync(vaultDir, { recursive: true });

  // Launch temporary Go sidecar to seed rapidly over HTTP
  const proc = spawn(sidecarBin, ['serve', '--sidecar', '--data', vaultDir, '--addr', '127.0.0.1:0'], {
    stdio: ['pipe', 'pipe', 'pipe'],
  });
  const ready = await new Promise((resolve, reject) => {
    let buf = '';
    proc.stdout.on('data', (chunk) => {
      buf += chunk.toString();
      for (const line of buf.split('\n')) {
        if (line.trim().startsWith('{')) {
          try {
            const j = JSON.parse(line.trim());
            if (j.ready) resolve(j);
          } catch {}
        }
      }
    });
    proc.once('error', reject);
    setTimeout(() => reject(new Error('Seed sidecar timeout')), 10_000);
  });

  const post = async (p, body) => {
    const res = await fetch(`${ready.url}${p}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
    });
    if (!res.ok) throw new Error(`POST ${p} failed: ${res.status}`);
    return res.json();
  };

  // Mark onboarding complete so app opens straight to workspace
  await fetch(`${ready.url}/api/v1/ui-prefs`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ onboarding_completed: true, sidebar_collapsed: true }),
  });

  // 1. Folders
  const folders = [];
  for (const name of ['Architecture', 'Product', 'Research', 'Engineering', 'Operations', 'Archive']) {
    folders.push(await post('/api/v1/folders', { name }));
  }

  // 2. 300-block Long Document
  const longBlocks = ['# BENCH_LONG_DOC — Systems Architecture Specification'];
  for (let i = 1; i <= 60; i++) {
    longBlocks.push(`## Section ${i}: Low-Latency Local Storage & Rendering`);
    longBlocks.push(
      `Paragraph ${i}.1 discussing SQLite WAL mode, FTS5 trigram indexing, XChaCha20-Poly1305 encryption, and smooth 120fps scrolling under sustained desktop workloads with **bold emphasis**, \`inline_code\`, and $E_${i} = mc^2$.`,
    );
    longBlocks.push(`- Task item ${i}.A: Verify memory footprint stays minimal across long sessions`);
    longBlocks.push(`- Task item ${i}.B: Measure p95 frame time during continuous scroll`);
    longBlocks.push(`> Callout insight ${i}: Compositor-threaded scrolling isolates paint smoothness from main-thread GC.`);
  }
  await post('/api/v1/notes', {
    title: 'BENCH_LONG_DOC — 300-Block Architecture Spec',
    folder_id: folders[0].id,
    tags: ['architecture', 'benchmark', 'performance'],
    markdown: longBlocks.join('\n\n'),
  });

  // 3. 6-Live-HTML-Blocks Stress Document
  const htmlBlocks = [];
  for (let i = 1; i <= 6; i++) {
    htmlBlocks.push(`## Live KPI Dashboard Widget #${i}`);
    htmlBlocks.push(
      `<!-- mote:html -->\n<div style="display:grid;grid-template-columns:repeat(3,1fr);gap:10px;padding:12px;border-radius:12px;background:var(--mote-surface);border:1px solid var(--mote-border)">
  <div style="padding:10px;border-radius:8px;background:var(--mote-card);border:1px solid var(--mote-border)">
    <div style="font-size:11px;color:var(--mote-muted)">Cluster #${i} Throughput</div>
    <div style="font-size:20px;font-weight:700;margin-top:4px">${(12400 + i * 730).toLocaleString()} req/s</div>
  </div>
  <div style="padding:10px;border-radius:8px;background:var(--mote-card);border:1px solid var(--mote-border)">
    <div style="font-size:11px;color:var(--mote-muted)">p95 Latency</div>
    <div style="font-size:20px;font-weight:700;margin-top:4px;color:var(--mote-accent)">${(2.1 + i * 0.3).toFixed(1)} ms</div>
  </div>
  <div style="padding:10px;border-radius:8px;background:var(--mote-card);border:1px solid var(--mote-border)">
    <div style="font-size:11px;color:var(--mote-muted)">Interactive Counter</div>
    <button id="btn${i}" style="margin-top:4px;padding:4px 10px;border-radius:6px;border:none;background:var(--mote-accent);color:#fff;cursor:pointer">Clicks: 0</button>
  </div>
</div>
<script>
  (function(){
    var s = window.mote.getState();
    var c = Number(s.clicks || 0);
    var b = document.getElementById('btn${i}');
    b.textContent = 'Clicks: ' + c;
    b.onclick = function(){ c++; b.textContent = 'Clicks: ' + c; window.mote.setState({clicks: c}); };
  })();
</script>\n<!-- /mote:html -->`,
    );
  }
  await post('/api/v1/notes', {
    title: 'BENCH_HTML_BLOCKS — 6 Interactive Live HTML Widgets',
    folder_id: folders[1].id,
    tags: ['html', 'dashboard', 'benchmark'],
    markdown: htmlBlocks.join('\n\n'),
  });

  // 4. 100 regular workspace notes for realistic search & switching
  const topics = ['architecture', 'sqlite', 'latency', 'roadmap', 'sync', 'encryption', 'mermaid', 'canvas', 'electron', 'sidecar'];
  for (let i = 1; i <= 100; i++) {
    const topic = topics[i % topics.length];
    await post('/api/v1/notes', {
      title: `Note ${String(i).padStart(3, '0')}: ${topic.toUpperCase()} Design & Benchmark Notes`,
      folder_id: folders[i % folders.length].id,
      tags: [topic, 'notes'],
      markdown: `# ${topic} Note #${i}\n\nDetailed notes about ${topic}, local-first performance, wikilinks, and knowledge graphs. Item index ${i}.`,
    });
  }

  // 5. Collection with 80 records
  const col = await post('/api/v1/collections', { name: 'Engineering Roadmap', folder_id: folders[1].id, template: 'tasks' });
  for (let i = 1; i <= 80; i++) {
    await post(`/api/v1/collections/${col.id}/records`, {
      title: `Milestone #${i}: Optimize subsystem ${topics[i % topics.length]}`,
    });
  }

  // 6. Infinite Canvas from Mermaid
  await post('/api/v1/whiteboards/from-mermaid', {
    title: 'System Architecture Canvas',
    folder_id: folders[0].id,
    code: `flowchart LR
      UI[Electron Renderer] --> IPC[Preload Bridge]
      IPC --> Main[Electron Main]
      Main --> Sidecar[Go Sidecar HTTP/SSE]
      Sidecar --> DB[(SQLite WAL + FTS5)]
      Sidecar --> Sync[E2EE Folder Sync]
      CLI[mote CLI / MCP] --> Sidecar`,
  });

  proc.stdin.end();
  await sleep(300);
  proc.kill('SIGTERM');
  console.log('[bench] Seed complete: 102 notes (incl. 300-block doc + 6-HTML-block doc), 80-row Collection, Canvas.');
}

async function benchSidecarStandalone(vaultDir) {
  console.log('[bench] Measuring Go Sidecar standalone boot, memory & API latency...');
  const t0 = performance.now();
  const proc = spawn(sidecarBin, ['serve', '--sidecar', '--data', vaultDir, '--addr', '127.0.0.1:0'], {
    stdio: ['pipe', 'pipe', 'pipe'],
  });
  const ready = await new Promise((resolve, reject) => {
    let buf = '';
    proc.stdout.on('data', (chunk) => {
      buf += chunk.toString();
      for (const line of buf.split('\n')) {
        if (line.trim().startsWith('{')) {
          try {
            const j = JSON.parse(line.trim());
            if (j.ready) resolve(j);
          } catch {}
        }
      }
    });
    proc.once('error', reject);
    setTimeout(() => reject(new Error('sidecar timeout')), 10_000);
  });
  const bootMs = Number((performance.now() - t0).toFixed(1));
  await sleep(500);
  const idleRss = readProcTreeRssMB(proc.pid);

  // Measure API latency: 50x workspace, 50x hybrid search
  const wsTimes = [];
  for (let i = 0; i < 50; i++) {
    const s = performance.now();
    await (await fetch(`${ready.url}/api/v1/workspace`)).json();
    wsTimes.push(performance.now() - s);
  }
  const searchTimes = [];
  const qs = ['architecture', 'sqlite', 'latency', 'dashboard', 'encryption'];
  for (let i = 0; i < 50; i++) {
    const s = performance.now();
    await (await fetch(`${ready.url}/api/v1/search?q=${qs[i % qs.length]}&mode=hybrid&limit=20`)).json();
    searchTimes.push(performance.now() - s);
  }

  const afterLoadRss = readProcTreeRssMB(proc.pid);
  const metrics = await (await fetch(`${ready.url}/api/v1/sidecar/metrics`)).json();
  proc.stdin.end();
  await sleep(250);
  proc.kill('SIGTERM');

  const avg = (a) => Number((a.reduce((x, y) => x + y, 0) / a.length).toFixed(2));
  const p95 = (a) => Number([...a].sort((x, y) => x - y)[Math.floor(a.length * 0.95)].toFixed(2));
  return {
    bootMs,
    idleRssMB: idleRss.totalMB,
    afterLoadRssMB: afterLoadRss.totalMB,
    heapAllocMB: Number(metrics.heap_alloc_mb.toFixed(2)),
    goSysMB: Number(metrics.sys_mb.toFixed(2)),
    workspaceApiAvgMs: avg(wsTimes),
    workspaceApiP95Ms: p95(wsTimes),
    hybridSearchAvgMs: avg(searchTimes),
    hybridSearchP95Ms: p95(searchTimes),
  };
}

async function benchElectronApp(vaultDir) {
  console.log('[bench] Launching packaged Mote.app (Electron + Go Sidecar) for real-world benchmark...');
  const outPath = path.join(os.tmpdir(), `mote-electron-bench-${Date.now()}.json`);
  if (fs.existsSync(outPath)) fs.unlinkSync(outPath);

  // Spin up a tiny loopback HTTP callback server so Mote.app requests macOS `footprint` externally (zero self-suspend!)
  const fpServer = http.createServer((req, res) => {
    let body = '';
    req.on('data', (c) => (body += c));
    req.on('end', () => {
      try {
        const msg = JSON.parse(body || '{}');
        const byType = {};
        let eTotal = 0;
        for (const p of msg.electronProcs || []) {
          const mb = readMacFootprintMB(p.pid) ?? 0;
          byType[p.type] = Number(((byType[p.type] ?? 0) + mb).toFixed(2));
          eTotal += mb;
          if (process.env.MOTE_BENCH_GPU_DUMP === '1' && p.type === 'GPU') {
            try {
              const raw = execFileSync('/usr/bin/footprint', ['-p', String(p.pid)], { encoding: 'utf8', timeout: 5000 });
              console.log(`\n--- GPU FOOTPRINT [${msg.label}] (pid ${p.pid}) ---\n${raw.split('\n').slice(0, 24).join('\n')}\n`);
            } catch {}
          }
        }
        const sMb = msg.sidecarPid ? (readMacFootprintMB(msg.sidecarPid) ?? 0) : 0;
        const reply = {
          electronPhysFootprintMB: Number(eTotal.toFixed(2)),
          electronByTypeFootprintMB: byType,
          sidecarPhysFootprintMB: Number(sMb.toFixed(2)),
          combinedPhysFootprintMB: Number((eTotal + sMb).toFixed(2)),
        };
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify(reply));
      } catch {
        res.writeHead(400);
        res.end('{}');
      }
    });
  });
  await new Promise((r) => fpServer.listen(0, '127.0.0.1', r));
  const fpPort = fpServer.address().port;
  const fpUrl = `http://127.0.0.1:${fpPort}/footprint`;

  try {
    await new Promise((resolve, reject) => {
      const proc = spawn(electronExe, ['--data', vaultDir, '--addr', '127.0.0.1:0'], {
        stdio: ['ignore', 'pipe', 'pipe'],
        env: {
          ...process.env,
          MOTE_BENCH_OUT: outPath,
          MOTE_BENCH_FP_URL: fpUrl,
          MOTE_ALLOW_MULTI_INSTANCE: '1',
        },
      });
      let stderr = '';
      proc.stderr.on('data', (c) => {
        stderr += c.toString();
      });
      const timer = setTimeout(() => {
        proc.kill('SIGKILL');
        reject(new Error(`Electron benchmark timed out after 90s.\n${stderr.slice(-1000)}`));
      }, 90_000);
      proc.once('exit', (code) => {
        clearTimeout(timer);
        if (fs.existsSync(outPath)) resolve();
        else reject(new Error(`Electron exited (code=${code}) without writing benchmark report.\n${stderr.slice(-1500)}`));
      });
    });
  } finally {
    fpServer.close();
  }

  const result = JSON.parse(fs.readFileSync(outPath, 'utf8'));
  fs.unlinkSync(outPath);
  return result;
}

function readMacFootprintMB(pid) {
  if (process.platform !== 'darwin' || !pid) return null;
  try {
    const out = execFileSync('/usr/bin/footprint', ['-p', String(pid)], { encoding: 'utf8', timeout: 5000 });
    const m = /Footprint:\s*([\d.]+)\s*(KB|MB|GB|B)/i.exec(out);
    if (!m) return null;
    const val = Number(m[1]);
    const unit = m[2].toUpperCase();
    return Number((unit === 'GB' ? val * 1024 : unit === 'MB' ? val : unit === 'KB' ? val / 1024 : val / (1024 * 1024)).toFixed(2));
  } catch {
    return null;
  }
}

async function benchMyGoBaseline() {
  const installedApp = '/Applications/Mote.app';
  const appSizeMB = fs.existsSync(installedApp) ? fmtMB(dirSizeBytes(installedApp)) : null;
  const binSizeMB = fs.existsSync(mygoBaselineBin) ? fmtMB(dirSizeBytes(mygoBaselineBin)) : null;
  let runningPid = null;
  let runningFootprintMB = null;
  let runningRssMB = null;
  try {
    const psOut = execFileSync('pgrep', ['-f', '/Applications/Mote.app/Contents/MacOS/mote'], { encoding: 'utf8' }).trim();
    const firstPid = Number(psOut.split('\n')[0]);
    if (Number.isFinite(firstPid) && firstPid > 0) {
      runningPid = firstPid;
      runningFootprintMB = readMacFootprintMB(firstPid);
      runningRssMB = readProcTreeRssMB(firstPid).totalMB;
    }
  } catch {
    // not running
  }
  return {
    installedAppBundleMB: appSizeMB,
    singleBinaryMB: binSizeMB,
    liveRunningPid: runningPid,
    livePhysFootprintMB: runningFootprintMB,
    liveRssMB: runningRssMB,
  };
}

async function main() {
  const vaultDir = path.join(os.tmpdir(), 'mote-bench-vault');
  await seedBenchVault(vaultDir);

  const dmgFiles = fs
    .readdirSync(path.join(repoRoot, 'desktop', 'release'))
    .filter((f) => f.endsWith('.dmg'));
  const dmgPath = dmgFiles[0] ? path.join(repoRoot, 'desktop', 'release', dmgFiles[0]) : '';

  const sizes = {
    mygoBinaryMB: fs.existsSync(mygoBaselineBin) ? fmtMB(dirSizeBytes(mygoBaselineBin)) : null,
    electronAppUnpackedMB: fmtMB(dirSizeBytes(electronAppDir)),
    electronDmgUlmoMB: dmgPath ? fmtMB(dirSizeBytes(dmgPath)) : null,
    appAsarMB: fmtMB(dirSizeBytes(path.join(electronAppDir, 'Contents', 'Resources', 'app.asar'))),
    goSidecarMB: fmtMB(dirSizeBytes(path.join(electronAppDir, 'Contents', 'Resources', 'bin', 'mote-sidecar'))),
    electronFrameworkMB: fmtMB(dirSizeBytes(path.join(electronAppDir, 'Contents', 'Frameworks'))),
  };

  const sidecarBench = await benchSidecarStandalone(vaultDir);
  const mygoBench = await benchMyGoBaseline(vaultDir);
  const electronBench = await benchElectronApp(vaultDir);

  const fullReport = {
    generatedAt: new Date().toISOString(),
    machine: `${os.platform()}/${os.arch()} · ${os.cpus()[0]?.model || 'unknown'} · ${(os.totalmem() / 1024 ** 3).toFixed(0)} GB RAM`,
    sizes,
    sidecarStandalone: sidecarBench,
    mygoBaseline: mygoBench,
    electronPackaged: electronBench,
  };

  const reportPath = path.join(repoRoot, 'bench-report.json');
  fs.writeFileSync(reportPath, JSON.stringify(fullReport, null, 2));
  console.log('\n==================== BENCHMARK SUMMARY ====================');
  console.log(JSON.stringify(fullReport, null, 2));
  console.log('===========================================================\n');
  console.log(`Saved full JSON report to ${reportPath}`);

  // Cleanup temp bench vault
  fs.rmSync(vaultDir, { recursive: true, force: true });
}

main().catch((err) => {
  console.error('[bench] FAILED:', err);
  process.exit(1);
});
