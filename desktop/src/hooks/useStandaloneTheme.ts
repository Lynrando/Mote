import { useEffect } from 'react';
import type { MoteApiClient } from '../api/client';

/**
 * Applies user's Theme (system/light/dark), Reduce Transparency, and Text Size
 * on <html> for lightweight standalone Electron windows (Quick Note, External .md).
 */
export function useStandaloneTheme(api: MoteApiClient, ready: boolean): void {
  useEffect(() => {
    if (!ready) return;
    let mode: 'system' | 'light' | 'dark' = 'system';
    const mq = window.matchMedia('(prefers-color-scheme: dark)');

    const applyDark = () => {
      const dark = mode === 'dark' || (mode === 'system' && mq.matches);
      document.documentElement.classList.toggle('dark', dark);
    };

    applyDark();
    void api
      .getUIPrefs()
      .then((prefs) => {
        if (prefs.theme_mode === 'light' || prefs.theme_mode === 'dark' || prefs.theme_mode === 'system') {
          mode = prefs.theme_mode;
        }
        document.documentElement.dataset.opaque = prefs.opaque_window ? 'true' : 'false';
        document.documentElement.dataset.fontScale = prefs.ui_font_scale || 'default';
        applyDark();
      })
      .catch(() => {});

    mq.addEventListener('change', applyDark);
    return () => mq.removeEventListener('change', applyDark);
  }, [api, ready]);
}
