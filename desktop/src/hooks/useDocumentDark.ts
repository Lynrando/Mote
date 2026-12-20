import { useSyncExternalStore } from 'react';

type Listener = () => void;

const listeners = new Set<Listener>();
let observer: MutationObserver | null = null;
let cachedDark = readDocumentDark();

function readDocumentDark(): boolean {
  return typeof document !== 'undefined' && document.documentElement.classList.contains('dark');
}

function notifyIfChanged(): void {
  const next = readDocumentDark();
  if (next === cachedDark) return;
  cachedDark = next;
  for (const fn of listeners) fn();
}

function ensureObserver(): void {
  if (observer || typeof document === 'undefined' || typeof MutationObserver === 'undefined') return;
  observer = new MutationObserver(() => {
    notifyIfChanged();
  });
  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class'],
  });
}

function subscribe(listener: Listener): () => void {
  ensureObserver();
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0 && observer) {
      observer.disconnect();
      observer = null;
    }
  };
}

function getSnapshot(): boolean {
  const cur = readDocumentDark();
  if (cur !== cachedDark) cachedDark = cur;
  return cachedDark;
}

/**
 * Synchronously notifies all subscribers after toggling `<html class="dark">`.
 * Prevents a 1-microtask MutationObserver lag during React theme transitions.
 */
export function syncDocumentDark(): void {
  notifyIfChanged();
}

/**
 * Reactively observes `<html class="dark">` via a single shared MutationObserver.
 * Keeps Canvas, Graph, Mermaid, and embedded SVG renderers in lockstep with
 * Workspace preferences, OS system appearance, standalone windows, and DOM toggles.
 */
export function useDocumentDark(): boolean {
  return useSyncExternalStore(subscribe, getSnapshot, () => false);
}
