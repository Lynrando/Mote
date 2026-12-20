import { useCallback, useEffect, useRef, useState } from 'react';
import {
  Blocks,
  Check,
  ChevronRight,
  Download,
  FolderOpen,
  FolderPlus,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Trash2,
  X,
} from 'lucide-react';
import { useWorkspace } from '../state/useWorkspace';
import { warmSkillsCache } from '../state/viewWarmCaches';
import { useAnimatedPresence } from '../hooks/useAnimatedPresence';
import { TopbarLeft, TopbarRight } from '../components/TopbarSlot';
import { PillSwitch } from '../components/PillSwitch';
import { AnimatedOverlay } from '../components/AnimatedOverlay';
import { Checkbox } from '../components/Checkbox';
import { compactHomePath } from '../utils/shortcuts';
import type { SkillSummary, SkillSyncConfig, SkillTargetInfo } from '../types/mote';

const TARGET_SHORT_LABELS: Record<string, string> = {
  agents: 'Agents',
  claude: 'Claude',
  codex: 'Codex',
  cursor: 'Cursor',
  agy: 'Antigravity',
  windsurf: 'Windsurf',
  gemini: 'Gemini',
};

function friendlyTargetBadge(target: string, label?: string): string {
  return TARGET_SHORT_LABELS[target.toLowerCase()] || label || target;
}

export default function SkillsView({ useGlobalTopbar = false }: { useGlobalTopbar?: boolean }) {
  const { api, sseTick, navigate, refreshWorkspace, pushToast, prefetchNote } = useWorkspace();
  const apiBase = api.getBaseUrl();
  const initialCached = warmSkillsCache.get(apiBase);

  const [skills, setSkills] = useState<SkillSummary[]>(() => initialCached?.skills ?? []);
  const [targets, setTargets] = useState<SkillTargetInfo[]>(() => initialCached?.targets ?? []);
  const [config, setConfig] = useState<SkillSyncConfig>(
    () =>
      initialCached?.config ?? {
        enabled_targets: ['agents', 'claude', 'codex', 'cursor', 'agy'],
        custom_dirs: [],
        auto_sync: false,
      },
  );
  const [loading, setLoading] = useState(() => !initialCached);

  // Popovers & Modals
  const [syncOpen, setSyncOpen] = useState(false);
  const [syncing, setSyncing] = useState(false);
  const [pruneDisabled, setPruneDisabled] = useState(false);
  const [customDirInput, setCustomDirInput] = useState('');
  const [createOpen, setCreateOpen] = useState(false);
  const [newSlug, setNewSlug] = useState('');
  const [newDesc, setNewDesc] = useState('');
  const [newBody, setNewBody] = useState('');
  const [creating, setCreating] = useState(false);
  const [importOpen, setImportOpen] = useState(false);
  const [importDir, setImportDir] = useState('');
  const [importing, setImporting] = useState(false);
  const [searchQuery, setSearchQuery] = useState('');
  const searchInputRef = useRef<HTMLInputElement | null>(null);
  const createPresence = useAnimatedPresence(createOpen, 170);
  const importPresence = useAnimatedPresence(importOpen, 170);

  const syncRef = useRef<HTMLDivElement | null>(null);

  const loadSkills = useCallback(async () => {
    try {
      const res = await api.listSkills();
      const nextSkills = res.skills || [];
      const nextTargets = res.targets || [];
      warmSkillsCache.set(apiBase, {
        skills: nextSkills,
        targets: nextTargets,
        config: res.config,
      });
      setSkills(nextSkills);
      setTargets(nextTargets);
      if (res.config) setConfig(res.config);
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to load Skills: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setLoading(false);
    }
  }, [api, apiBase, pushToast]);

  useEffect(() => {
    void loadSkills();
  }, [loadSkills, sseTick]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
        e.preventDefault();
        searchInputRef.current?.focus();
        searchInputRef.current?.select();
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  useEffect(() => {
    if (!syncOpen && !createOpen && !importOpen) return;
    const onDown = (e: MouseEvent) => {
      if (syncOpen && syncRef.current && !syncRef.current.contains(e.target as Node)) {
        setSyncOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        setSyncOpen(false);
        setCreateOpen(false);
        setImportOpen(false);
      }
    };
    window.addEventListener('mousedown', onDown);
    window.addEventListener('keydown', onKey, true);
    return () => {
      window.removeEventListener('mousedown', onDown);
      window.removeEventListener('keydown', onKey, true);
    };
  }, [createOpen, importOpen, syncOpen]);

  const toggleTarget = async (targetName: string, checked: boolean) => {
    const nextTargets = checked
      ? Array.from(new Set([...config.enabled_targets, targetName]))
      : config.enabled_targets.filter((t) => t !== targetName);
    const nextCfg: SkillSyncConfig = { ...config, enabled_targets: nextTargets };
    setConfig(nextCfg);
    try {
      await api.updateSkillSyncConfig(nextCfg);
      await loadSkills();
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to save targets: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const toggleAutoSync = async (auto_sync: boolean) => {
    const nextCfg: SkillSyncConfig = { ...config, auto_sync };
    setConfig(nextCfg);
    try {
      await api.updateSkillSyncConfig(nextCfg);
      await loadSkills();
      pushToast({
        kind: 'success',
        message: auto_sync ? 'Auto-sync enabled for this computer' : 'Auto-sync disabled for this computer',
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Failed to update auto-sync: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const sortedTargets = [...targets].sort((a, b) => Number(Boolean(b.detected)) - Number(Boolean(a.detected)));

  const handleSync = async (slug?: string) => {
    setSyncing(true);
    try {
      const customDir = customDirInput.trim();
      const res = await api.syncSkills({
        skill: slug,
        targets: customDir ? undefined : config.enabled_targets,
        custom_dir: customDir || undefined,
        prune: pruneDisabled,
      });
      await loadSkills();
      const installed = res.results.filter((r) => r.status === 'installed' || r.status === 'updated').length;
      const upToDate = res.results.filter((r) => r.status === 'up_to_date').length;
      const conflicts = res.results.filter((r) => r.status === 'skipped_unmanaged' || r.status === 'error').length;
      const pruned = (res.pruned || []).length;
      const summary = [
        installed > 0 ? `${installed} synced` : null,
        upToDate > 0 ? `${upToDate} up to date` : null,
        pruned > 0 ? `${pruned} pruned` : null,
        conflicts > 0 ? `${conflicts} skipped` : null,
      ]
        .filter(Boolean)
        .join(', ');
      pushToast({
        kind: conflicts > 0 ? 'info' : 'success',
        message: summary ? `Skills sync: ${summary}` : 'No enabled skills or targets selected',
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Sync failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setSyncing(false);
    }
  };

  const handleToggleSkill = async (skill: SkillSummary, enabled: boolean) => {
    setSkills((prev) => prev.map((s) => (s.id === skill.id ? { ...s, enabled } : s)));
    try {
      await api.updateSkill(skill.slug, { enabled });
      await loadSkills();
    } catch (err) {
      pushToast({ kind: 'error', message: `Update failed: ${err instanceof Error ? err.message : String(err)}` });
      await loadSkills();
    }
  };

  const handleCreateSkill = async () => {
    const slug = newSlug.trim();
    if (!slug || creating) return;
    setCreating(true);
    try {
      const desc = newDesc.trim() || `Custom Mote skill: ${slug}`;
      const body =
        newBody.trim() ||
        `# ${slug}\n\nDescribe when an AI agent should trigger this skill and the exact steps it should follow.\n`;
      const created = await api.createSkill({ slug, description: desc, content: body, enabled: true });
      setCreateOpen(false);
      setNewSlug('');
      setNewDesc('');
      setNewBody('');
      await Promise.all([loadSkills(), refreshWorkspace()]);
      pushToast({ kind: 'success', message: `Created skill "${created.slug}"` });
      if (created.primary_note_id) {
        navigate({ kind: 'note', noteId: created.primary_note_id });
      }
    } catch (err) {
      pushToast({ kind: 'error', message: `Create failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setCreating(false);
    }
  };

  const handleImportSkill = async () => {
    const dir = importDir.trim();
    if (!dir || importing) return;
    setImporting(true);
    try {
      const imported = await api.importSkillDir(dir);
      setImportOpen(false);
      setImportDir('');
      await Promise.all([loadSkills(), refreshWorkspace()]);
      pushToast({ kind: 'success', message: `Imported skill "${imported.slug}"` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Import failed: ${err instanceof Error ? err.message : String(err)}` });
    } finally {
      setImporting(false);
    }
  };

  const handleResetBuiltin = async (skill: SkillSummary) => {
    try {
      await api.resetBuiltinSkill(skill.slug);
      await loadSkills();
      pushToast({ kind: 'success', message: `Restored "${skill.slug}" to default (previous version saved as backup)` });
    } catch (err) {
      pushToast({ kind: 'error', message: `Reset failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const handleDeleteSkill = async (skill: SkillSummary) => {
    try {
      await api.deleteSkill(skill.slug, false);
      await Promise.all([loadSkills(), refreshWorkspace()]);
      pushToast({
        kind: 'undo',
        message: `Moved "${skill.slug}" to Trash`,
        onUndo: async () => {
          if (skill.is_multi_file) {
            await api.restoreFolder(skill.id);
            if (skill.primary_note_id) await api.restoreNote(skill.primary_note_id).catch(() => {});
          } else if (skill.primary_note_id) {
            await api.restoreNote(skill.primary_note_id);
          }
          await Promise.all([loadSkills(), refreshWorkspace()]);
        },
      });
    } catch (err) {
      pushToast({ kind: 'error', message: `Delete failed: ${err instanceof Error ? err.message : String(err)}` });
    }
  };

  const statusDotColor = (st: string) => {
    if (st === 'synced' || st === 'up_to_date' || st === 'installed' || st === 'updated') return 'bg-emerald-500';
    if (st === 'outdated') return 'bg-amber-500';
    if (st === 'unmanaged_conflict' || st === 'skipped_unmanaged') return 'bg-rose-500';
    return 'bg-zinc-400/50';
  };

  const topbarLeftNode = (
    <div className="flex items-center gap-2">
      <div className="mote-glass-pill mote-no-drag inline-flex h-[34px] items-center gap-1.5 rounded-full px-[12px] text-[12.5px]">
        <button
          type="button"
          onClick={() => navigate({ kind: 'home' })}
          className="rounded-full px-1.5 py-0.5 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
        >
          Workspace
        </button>
        <ChevronRight className="h-[12px] w-[12px] shrink-0 text-[var(--mote-muted)]" />
        <Blocks className="h-[13.5px] w-[13.5px] shrink-0 text-[var(--mote-accent)]" />
        <h1 className="m-0 text-[12.5px] font-semibold text-[var(--mote-fg)]">Skills</h1>
      </div>
      <span className="text-[12px] tabular-nums text-[var(--mote-muted)]">
        {skills.length} {skills.length === 1 ? 'skill' : 'skills'}
      </span>
    </div>
  );

  const topbarRightNode = (
    <div className="flex items-center gap-[4px]">
      {/* Sync to Apps Popover */}
      <div ref={syncRef} className="relative">
        <button
          type="button"
          data-testid="skills-sync-trigger"
          onClick={() => setSyncOpen((v) => !v)}
          className="mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
        >
          <RefreshCw className={`h-3.5 w-3.5 ${syncing ? 'animate-spin text-[var(--mote-accent)]' : ''}`} />
          <span>Sync to Apps</span>
        </button>

        <AnimatedOverlay
          open={syncOpen}
          variant="pop-in"
          testId="skills-sync-popover"
          className="mote-glass-popover absolute right-0 top-full z-50 mt-2 w-[350px] rounded-[18px] p-4"
        >
            <div className="mb-2.5 flex items-center justify-between">
              <div>
                <div className="text-[13px] font-semibold text-[var(--mote-fg)]">External Agent Targets</div>
                <div className="text-[10.5px] text-[var(--mote-muted)]">This device only · not synced across computers</div>
              </div>
              <span className="text-[11px] text-[var(--mote-muted)]">{config.enabled_targets.length} selected</span>
            </div>

            <div className="mb-3 max-h-[240px] space-y-1.5 overflow-y-auto pr-0.5">
              {sortedTargets.map((t) => {
                const checked = config.enabled_targets.includes(t.name);
                return (
                  <div
                    key={t.name}
                    className="flex items-center justify-between rounded-[10px] border border-[var(--mote-border)]/70 bg-[var(--mote-surface)] px-2.5 py-2"
                  >
                    <div className="min-w-0 pr-2">
                      <div className="flex items-center gap-1.5">
                        <span className="text-[12.5px] font-medium text-[var(--mote-fg)]">{t.label}</span>
                        {t.detected && (
                          <span className="rounded-full bg-emerald-500/12 px-1.5 py-[0.5px] text-[9.5px] font-medium text-emerald-600 dark:text-emerald-400">
                            Installed
                          </span>
                        )}
                      </div>
                      <div className="truncate font-mono text-[10.5px] text-[var(--mote-muted)]" title={t.base_dir}>
                        {compactHomePath(t.base_dir)}
                      </div>
                    </div>
                    <PillSwitch
                      checked={checked}
                      ariaLabel={`Sync to ${t.label}`}
                      onChange={(next) => void toggleTarget(t.name, next)}
                    />
                  </div>
                );
              })}
            </div>

            <div className="mb-3 space-y-2 border-t border-[var(--mote-border)] pt-2.5">
              <div className="flex items-center justify-between text-[12px]">
                <span className="text-[var(--mote-fg)]">Auto-sync on edit &amp; workspace sync</span>
                <PillSwitch
                  checked={Boolean(config.auto_sync)}
                  ariaLabel="Auto-sync skills on this computer"
                  onChange={(next) => void toggleAutoSync(next)}
                />
              </div>
              <div className="flex gap-1.5">
                <input
                  value={customDirInput}
                  onChange={(e) => setCustomDirInput(e.target.value)}
                  placeholder="Optional custom folder path…"
                  className="mote-field-pill h-[32px] min-w-0 flex-1 px-3.5 text-[12px]"
                />
                {window.moteDesktop?.pickFolder && (
                  <button
                    type="button"
                    title="Choose custom sync folder"
                    onClick={async () => {
                      const picked = await window.moteDesktop?.pickFolder?.('Choose Skill Sync Folder');
                      if (picked) setCustomDirInput(picked);
                    }}
                    className="mote-glass-btn inline-flex h-[32px] w-[32px] shrink-0 items-center justify-center text-[var(--mote-muted)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <FolderOpen className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
              <label className="flex items-center gap-2 text-[12px] text-[var(--mote-fg)] cursor-pointer select-none">
                <Checkbox
                  checked={pruneDisabled}
                  onChange={(e) => setPruneDisabled(e.target.checked)}
                  aria-label="Prune disabled skills"
                />
                <span>Prune disabled Mote skills on target</span>
              </label>
            </div>

            <button
              type="button"
              data-testid="skills-sync-now-btn"
              disabled={syncing}
              onClick={() => void handleSync()}
              className="mote-glass-accent flex h-[34px] w-full items-center justify-center gap-1.5 rounded-full text-[12.5px] font-medium disabled:opacity-50 cursor-pointer"
            >
              <RefreshCw className={`h-3.5 w-3.5 ${syncing ? 'animate-spin' : ''}`} />
              <span>{syncing ? 'Syncing…' : 'Sync Enabled Skills Now'}</span>
            </button>
        </AnimatedOverlay>
      </div>

      <button
        type="button"
        onClick={() => setImportOpen(true)}
        className="mote-glass-pill inline-flex h-[34px] items-center gap-1.5 rounded-full px-3 text-[12px] font-medium text-[var(--mote-fg)] hover:bg-white/80 dark:hover:bg-white/15 cursor-pointer"
      >
        <Download className="h-3.5 w-3.5" />
        <span>Import</span>
      </button>

      <button
        type="button"
        data-testid="skills-new-btn"
        onClick={() => setCreateOpen(true)}
        className="mote-glass-accent inline-flex h-[34px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium hover:opacity-92 cursor-pointer"
      >
        <Plus className="h-3.5 w-3.5" />
        <span>New Skill</span>
      </button>
    </div>
  );

  return (
    <div className="flex h-full min-h-0 flex-1 flex-col overflow-hidden">
      {useGlobalTopbar ? (
        <>
          <TopbarLeft>{topbarLeftNode}</TopbarLeft>
          <TopbarRight>{topbarRightNode}</TopbarRight>
        </>
      ) : (
        <div className="flex h-[52px] shrink-0 items-center justify-between border-b border-[var(--mote-border)] px-6">
          {topbarLeftNode}
          {topbarRightNode}
        </div>
      )}

      <div
        data-mote-scroll="primary"
        className={`flex-1 overflow-y-auto px-6 pb-16 ${useGlobalTopbar ? 'pt-[74px]' : 'pt-6'}`}
      >
        <div className="mote-view-in mx-auto w-full max-w-[920px] space-y-4">
          {loading ? (
            <div className="py-12 text-center text-[13px] text-[var(--mote-muted)]">Loading Skills…</div>
          ) : skills.length === 0 ? (
            <div className="flex flex-col items-center justify-center py-16 text-center">
              <div className="mb-3 flex h-11 w-11 items-center justify-center rounded-full bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]">
                <Blocks className="h-5 w-5" />
              </div>
              <div className="text-[14px] font-semibold text-[var(--mote-fg)]">No skills yet</div>
              <p className="mt-1 max-w-[320px] text-[12.5px] text-[var(--mote-muted)]">
                Create a reusable agent skill or import an existing skill folder to sync across your AI tools.
              </p>
              <div className="mt-4 flex items-center gap-2">
                <button
                  type="button"
                  onClick={() => setCreateOpen(true)}
                  className="mote-glass-accent inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium cursor-pointer"
                >
                  <Plus className="h-3.5 w-3.5" /> New Skill
                </button>
                <button
                  type="button"
                  onClick={() => setImportOpen(true)}
                  className="mote-glass-pill inline-flex h-[32px] items-center gap-1.5 rounded-full px-3.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                >
                  <Download className="h-3.5 w-3.5" /> Import
                </button>
              </div>
            </div>
          ) : (
            <>
              <div className="mote-glass-pill mote-glass-input flex h-[36px] max-w-[320px] items-center gap-2 rounded-full px-3.5 text-[12.5px]">
                <Search className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                <input
                  ref={searchInputRef}
                  value={searchQuery}
                  onChange={(e) => setSearchQuery(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      if (searchQuery) setSearchQuery('');
                      else e.currentTarget.blur();
                    }
                  }}
                  placeholder="Filter skills…"
                  aria-label="Filter skills"
                  className="min-w-0 flex-1 bg-transparent text-[12.5px] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-muted)]/75"
                />
                {searchQuery && (
                  <button
                    type="button"
                    aria-label="Clear search"
                    onClick={() => setSearchQuery('')}
                    className="inline-flex h-[18px] w-[18px] items-center justify-center rounded-full text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                  >
                    <X className="h-3 w-3" />
                  </button>
                )}
              </div>

              {(() => {
                const q = searchQuery.trim().toLowerCase();
                const filteredSkills = q
                  ? skills.filter(
                      (sk) =>
                        sk.slug.toLowerCase().includes(q) ||
                        (sk.description || '').toLowerCase().includes(q) ||
                        (sk.sync_status || []).some((st) => st.label.toLowerCase().includes(q) || st.target.toLowerCase().includes(q)),
                    )
                  : skills;
                if (filteredSkills.length === 0) {
                  return (
                    <div className="flex flex-col items-center justify-center py-14 text-center">
                      <Search className="mb-2 h-6 w-6 text-[var(--mote-muted)] opacity-55" />
                      <div className="text-[14px] font-semibold text-[var(--mote-fg)]">
                        No skills matching “{searchQuery.trim()}”
                      </div>
                      <button
                        type="button"
                        onClick={() => setSearchQuery('')}
                        className="mote-glass-pill mt-3 rounded-full px-3.5 py-1.5 text-[12px] font-medium text-[var(--mote-fg)] cursor-pointer"
                      >
                        Clear search
                      </button>
                    </div>
                  );
                }
                return (
            <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
              {filteredSkills.map((sk) => {
                const isBuiltin = Boolean(sk.builtin_id);
                // Show targets enabled on THIS device OR already present on this device (zero noise for uninstalled apps)
                const enabledStatuses = (sk.sync_status || []).filter(
                  (st) => config.enabled_targets.includes(st.target) || st.status !== 'not_installed',
                );
                return (
                  <div
                    key={sk.id}
                    data-testid={`skill-card-${sk.slug}`}
                    onMouseEnter={() => sk.primary_note_id && void prefetchNote(sk.primary_note_id)}
                    onClick={(e) =>
                      sk.primary_note_id &&
                      navigate({ kind: 'note', noteId: sk.primary_note_id }, { split: e.metaKey || e.ctrlKey })
                    }
                    className={`mote-card mote-card-interactive group flex cursor-pointer flex-col justify-between rounded-[18px] p-4 ${
                      sk.enabled ? 'border-[var(--mote-border)]' : 'border-[var(--mote-border)]/70 opacity-65'
                    }`}
                  >
                    <div>
                      <div className="mb-2 flex items-start justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-2.5">
                          <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px] bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]">
                            <Blocks className="h-4 w-4" />
                          </div>
                          <div className="min-w-0">
                            <div className="flex items-center gap-1.5">
                              <span className="truncate text-[14px] font-semibold text-[var(--mote-fg)]">
                                {sk.slug}
                              </span>
                              <span
                                className={`shrink-0 rounded-full px-1.5 py-[1px] text-[10px] font-medium ${
                                  isBuiltin
                                    ? 'bg-[var(--mote-accent-soft)] text-[var(--mote-accent)]'
                                    : 'bg-[var(--mote-wash-hover)] text-[var(--mote-muted)]'
                                }`}
                              >
                                {isBuiltin ? 'Built-in' : 'Custom'}
                              </span>
                            </div>
                            <div className="text-[11px] text-[var(--mote-muted)]">
                              {sk.is_multi_file ? (
                                <button
                                  type="button"
                                  title="Browse all files in this skill bundle"
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    navigate({ kind: 'home', folderId: sk.id }, { split: e.metaKey || e.ctrlKey });
                                  }}
                                  className="inline-flex items-center gap-1 rounded px-0.5 text-[var(--mote-accent)] hover:underline cursor-pointer"
                                >
                                  <FolderOpen className="h-3 w-3" />
                                  <span>{sk.file_count} files · Bundle</span>
                                </button>
                              ) : (
                                <span>{sk.file_count} file · SKILL.md</span>
                              )}
                            </div>
                          </div>
                        </div>

                        <PillSwitch
                          checked={sk.enabled}
                          ariaLabel={`Enable ${sk.slug}`}
                          onChange={(next) => void handleToggleSkill(sk, next)}
                        />
                      </div>

                      <p className="mb-3 line-clamp-2 min-h-[36px] text-[12.5px] leading-[1.5] text-[var(--mote-muted)]">
                        {sk.description || 'Reusable agent workflow stored in Mote.'}
                      </p>
                    </div>

                    <div className="flex items-center justify-between gap-2 border-t border-[var(--mote-border)]/70 pt-2.5">
                      {/* Per-app sync indicator dots */}
                      <div className="flex flex-wrap items-center gap-1.5">
                        {enabledStatuses.length > 0 ? (
                          enabledStatuses.slice(0, 5).map((st) => (
                            <span
                              key={st.target}
                              title={`${st.label}: ${st.status.replace(/_/g, ' ')} (${compactHomePath(st.dir)})`}
                              className="inline-flex items-center gap-1 rounded-full bg-[var(--mote-wash-hover)] px-2 py-[2px] text-[10.5px] text-[var(--mote-muted)]"
                            >
                              <span className={`h-1.5 w-1.5 rounded-full ${statusDotColor(st.status)}`} />
                              <span>{friendlyTargetBadge(st.target, st.label)}</span>
                            </span>
                          ))
                        ) : (
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              setSyncOpen(true);
                            }}
                            className="rounded-full px-2 py-[2px] text-[10.5px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            Select apps to sync…
                          </button>
                        )}
                      </div>

                      {/* 0pt-jitter hover actions */}
                      <div
                        onClick={(e) => e.stopPropagation()}
                        className="flex shrink-0 items-center gap-0.5 opacity-0 transition-opacity group-hover:opacity-100 focus-within:opacity-100"
                      >
                        {sk.is_multi_file && (
                          <button
                            type="button"
                            title="Browse skill files"
                            aria-label={`Browse files in ${sk.slug}`}
                            onClick={(e) =>
                              navigate({ kind: 'home', folderId: sk.id }, { split: e.metaKey || e.ctrlKey })
                            }
                            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            <FolderOpen className="h-3.5 w-3.5" />
                          </button>
                        )}
                        <button
                          type="button"
                          title="Sync this skill now"
                          onClick={() => void handleSync(sk.slug)}
                          className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                        >
                          <RefreshCw className="h-3.5 w-3.5" />
                        </button>
                        {isBuiltin ? (
                          <button
                            type="button"
                            title="Reset to default version"
                            onClick={() => void handleResetBuiltin(sk)}
                            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] hover:text-[var(--mote-fg)] cursor-pointer"
                          >
                            <RotateCcw className="h-3.5 w-3.5" />
                          </button>
                        ) : (
                          <button
                            type="button"
                            title="Move skill to Trash"
                            onClick={() => void handleDeleteSkill(sk)}
                            className="inline-flex h-[24px] w-[24px] items-center justify-center rounded-[7px] text-[var(--mote-muted)] hover:bg-rose-500/12 hover:text-rose-500 cursor-pointer"
                          >
                            <Trash2 className="h-3.5 w-3.5" />
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                );
              })}
            </div>
                );
              })()}
            </>
          )}
        </div>
      </div>

      {/* Create Skill Modal */}
      {createPresence.mounted && (
        <div
          inert={createPresence.closing || undefined}
          className={`mote-scrim fixed inset-0 z-50 flex items-center justify-center p-4 ${
            createPresence.closing ? 'mote-scrim-out' : 'mote-fade-in'
          }`}
          onClick={() => setCreateOpen(false)}
        >
          <div
            data-testid="skills-create-modal"
            onClick={(e) => e.stopPropagation()}
            className={`mote-glass-sheet w-full max-w-[448px] rounded-[24px] p-5 ${
              createPresence.closing ? 'mote-sheet-out' : 'mote-sheet-in'
            }`}
          >
            <div className="mb-3.5 flex items-center justify-between">
              <div className="flex items-center gap-2">
                <FolderPlus className="h-4 w-4 text-[var(--mote-accent)]" />
                <span className="text-[14px] font-semibold text-[var(--mote-fg)]">New Agent Skill</span>
              </div>
              <button
                type="button"
                onClick={() => setCreateOpen(false)}
                className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="space-y-3 text-[12.5px]">
              <div>
                <label className="mb-1 block pl-1 text-[11.5px] font-medium text-[var(--mote-muted)]">Slug</label>
                <div className="mote-field-pill flex h-[34px] items-center gap-1.5 px-3.5">
                  <span className="select-none font-mono text-[12.5px] text-[var(--mote-muted)]">/</span>
                  <input
                    autoFocus
                    data-testid="skill-slug-input"
                    value={newSlug}
                    onChange={(e) => setNewSlug(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && newSlug.trim()) {
                        e.preventDefault();
                        void handleCreateSkill();
                      }
                    }}
                    placeholder="e.g. weekly-review"
                    className="h-full min-w-0 flex-1 bg-transparent p-0 font-mono text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:font-sans placeholder:text-[var(--mote-placeholder)]"
                  />
                </div>
              </div>
              <div>
                <label className="mb-1 block pl-1 text-[11.5px] font-medium text-[var(--mote-muted)]">Description</label>
                <div className="mote-field-pill flex h-[34px] items-center px-3.5">
                  <input
                    data-testid="skill-desc-input"
                    value={newDesc}
                    onChange={(e) => setNewDesc(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === 'Enter' && newSlug.trim()) {
                        e.preventDefault();
                        void handleCreateSkill();
                      }
                    }}
                    placeholder="When agents should trigger this skill…"
                    className="h-full min-w-0 flex-1 bg-transparent p-0 text-[12.5px] leading-none text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                  />
                </div>
              </div>
              <div>
                <label className="mb-1 block pl-1 text-[11.5px] font-medium text-[var(--mote-muted)]">
                  Instructions
                </label>
                <div className="mote-code-well">
                  <div className="flex h-[26px] items-center justify-between border-b border-[var(--mote-border)]/70 bg-white/45 px-3.5 dark:bg-white/[0.035]">
                    <span className="font-mono text-[10px] font-semibold tracking-wider text-[var(--mote-muted)] uppercase">
                      Markdown
                    </span>
                    <span className="font-mono text-[10px] text-[var(--mote-placeholder)]">⌘↵ to create</span>
                  </div>
                  <textarea
                    value={newBody}
                    onChange={(e) => setNewBody(e.target.value)}
                    onKeyDown={(e) => {
                      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && newSlug.trim()) {
                        e.preventDefault();
                        void handleCreateSkill();
                      }
                    }}
                    rows={4}
                    placeholder="# Workflow&#10;1. Read recent notes..."
                    className="w-full resize-none bg-transparent px-3.5 py-2.5 font-mono text-[12px] leading-[1.6] text-[var(--mote-fg)] outline-none placeholder:text-[var(--mote-placeholder)]"
                  />
                </div>
              </div>
            </div>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setCreateOpen(false)}
                className="mote-glass-btn inline-flex h-[32px] items-center rounded-full px-4 text-[12.5px] font-medium cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                data-testid="skill-create-submit"
                disabled={!newSlug.trim() || creating}
                onClick={() => void handleCreateSkill()}
                className="mote-glass-accent inline-flex h-[32px] items-center gap-1.5 rounded-full px-4 text-[12.5px] font-medium hover:brightness-105 disabled:opacity-45 cursor-pointer"
              >
                <Check className="h-3.5 w-3.5" />
                <span>{creating ? 'Creating…' : 'Create & Edit'}</span>
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Import External Skill Modal */}
      {importPresence.mounted && (
        <div
          inert={importPresence.closing || undefined}
          className={`mote-scrim fixed inset-0 z-50 flex items-center justify-center p-4 ${
            importPresence.closing ? 'mote-scrim-out' : 'mote-fade-in'
          }`}
          onClick={() => setImportOpen(false)}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            className={`mote-glass-sheet w-full max-w-[432px] rounded-[24px] p-5 ${
              importPresence.closing ? 'mote-sheet-out' : 'mote-sheet-in'
            }`}
          >
            <div className="mb-3 flex items-center justify-between">
              <span className="text-[14px] font-semibold text-[var(--mote-fg)]">Import Skill Directory</span>
              <button
                type="button"
                onClick={() => setImportOpen(false)}
                className="rounded-full p-1 text-[var(--mote-muted)] hover:bg-[var(--mote-wash-hover)] cursor-pointer"
              >
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="flex gap-2">
              <div className="mote-field-pill flex h-[34px] min-w-0 flex-1 items-center gap-2 px-3.5">
                <FolderOpen className="h-3.5 w-3.5 shrink-0 text-[var(--mote-muted)]" />
                <input
                  autoFocus
                  value={importDir}
                  onChange={(e) => setImportDir(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && importDir.trim()) {
                      e.preventDefault();
                      void handleImportSkill();
                    }
                  }}
                  placeholder="/path/to/skill-folder (containing SKILL.md)"
                  className="h-full min-w-0 flex-1 bg-transparent p-0 font-mono text-[12px] leading-none text-[var(--mote-fg)] outline-none placeholder:font-sans placeholder:text-[var(--mote-placeholder)]"
                />
              </div>
              {window.moteDesktop?.pickFolder && (
                <button
                  type="button"
                  onClick={async () => {
                    const picked = await window.moteDesktop?.pickFolder?.('Choose Skill Directory');
                    if (picked) setImportDir(picked);
                  }}
                  className="mote-glass-btn inline-flex h-[34px] shrink-0 items-center gap-1 px-3.5 text-[12px] font-medium cursor-pointer"
                >
                  <FolderOpen className="h-3.5 w-3.5" />
                  <span>Browse</span>
                </button>
              )}
            </div>
            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => setImportOpen(false)}
                className="mote-glass-btn inline-flex h-[32px] items-center rounded-full px-4 text-[12.5px] font-medium cursor-pointer"
              >
                Cancel
              </button>
              <button
                type="button"
                disabled={!importDir.trim() || importing}
                onClick={() => void handleImportSkill()}
                className="mote-glass-accent inline-flex h-[32px] items-center rounded-full px-4 text-[12.5px] font-medium hover:brightness-105 disabled:opacity-45 cursor-pointer"
              >
                {importing ? 'Importing…' : 'Import Skill'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
