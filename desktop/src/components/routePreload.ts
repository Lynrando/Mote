import type { AppRoute } from '../types/mote';

export const loadHomeView = () => import('../views/HomeView');
export const loadInboxView = () => import('../views/InboxView');
export const loadSkillsView = () => import('../views/SkillsView');
export const loadNoteEditor = () => import('../editor/NoteEditor');
export const loadCollectionView = () => import('../views/CollectionView');
export const loadWhiteboardView = () => import('../views/WhiteboardView');
export const loadGraphView = () => import('../views/GraphView');
export const loadHiddenSpaceView = () => import('../views/HiddenSpaceView');
export const loadSettingsView = () => import('../views/SettingsView');
export const loadCommandPalette = () => import('../views/CommandPalette').then((m) => ({ default: m.CommandPalette }));
export const loadLintModal = () => import('./LintModal').then((m) => ({ default: m.LintModal }));

const ROUTE_CHUNK_LOADERS: Record<AppRoute['kind'], () => Promise<unknown>> = {
  home: loadHomeView,
  inbox: loadInboxView,
  skills: loadSkillsView,
  note: loadNoteEditor,
  collection: loadCollectionView,
  whiteboard: loadWhiteboardView,
  graph: loadGraphView,
  hidden: loadHiddenSpaceView,
  settings: loadSettingsView,
};

export function preloadRouteChunk(kind: AppRoute['kind']): void {
  const loader = ROUTE_CHUNK_LOADERS[kind];
  if (loader) {
    void loader().catch(() => {});
  }
}
