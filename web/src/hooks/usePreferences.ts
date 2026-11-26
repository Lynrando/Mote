import { useCallback, useEffect, useState } from 'react';

export type ThemeMode = 'light' | 'dark' | 'system';
export type FontSizeOption = 'sm' | 'md' | 'lg';
export type LineWidthOption = 640 | 720 | 840;

export interface UserPreferences {
  theme: ThemeMode;
  fontSize: FontSizeOption;
  lineWidth: LineWidthOption;
  sidebarCollapsed: boolean;
}

const STORAGE_KEY = 'mote_prefs_v1';

const DEFAULT_PREFS: UserPreferences = {
  theme: 'system',
  fontSize: 'md',
  lineWidth: 720,
  sidebarCollapsed: false,
};

const FONT_SIZE_PX: Record<FontSizeOption, string> = {
  sm: '14.5px',
  md: '16px',
  lg: '17.5px',
};

function loadPreferences(): UserPreferences {
  if (typeof window === 'undefined') return DEFAULT_PREFS;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_PREFS;
    const parsed = JSON.parse(raw) as Partial<UserPreferences>;
    return {
      theme: parsed.theme === 'light' || parsed.theme === 'dark' || parsed.theme === 'system'
        ? parsed.theme
        : DEFAULT_PREFS.theme,
      fontSize: parsed.fontSize === 'sm' || parsed.fontSize === 'md' || parsed.fontSize === 'lg'
        ? parsed.fontSize
        : DEFAULT_PREFS.fontSize,
      lineWidth: parsed.lineWidth === 640 || parsed.lineWidth === 720 || parsed.lineWidth === 840
        ? parsed.lineWidth
        : DEFAULT_PREFS.lineWidth,
      sidebarCollapsed: Boolean(parsed.sidebarCollapsed),
    };
  } catch {
    return DEFAULT_PREFS;
  }
}

function getSystemDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false;
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches;
}

export function usePreferences() {
  const [prefs, setPrefs] = useState<UserPreferences>(loadPreferences);
  const [systemDark, setSystemDark] = useState<boolean>(getSystemDark);

  const resolvedTheme: 'light' | 'dark' =
    prefs.theme === 'system' ? (systemDark ? 'dark' : 'light') : prefs.theme;

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return;
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const onChange = (e: MediaQueryListEvent) => setSystemDark(e.matches);
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onChange);
      return () => mq.removeEventListener('change', onChange);
    }
    return undefined;
  }, []);

  useEffect(() => {
    if (typeof document === 'undefined') return;
    const root = document.documentElement;
    if (resolvedTheme === 'dark') {
      root.classList.add('dark');
      root.style.colorScheme = 'dark';
    } else {
      root.classList.remove('dark');
      root.style.colorScheme = 'light';
    }
    root.style.setProperty('--editor-font-size', FONT_SIZE_PX[prefs.fontSize]);
    root.style.setProperty('--editor-max-width', `${prefs.lineWidth}px`);

    const metaTheme = document.querySelector('meta[name="theme-color"]');
    if (metaTheme) {
      metaTheme.setAttribute('content', resolvedTheme === 'dark' ? '#161618' : '#f7f6f3');
    }
  }, [resolvedTheme, prefs.fontSize, prefs.lineWidth]);

  const updatePrefs = useCallback((patch: Partial<UserPreferences>) => {
    setPrefs((prev) => {
      const next = { ...prev, ...patch };
      try {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
      } catch {
        // Ignore storage quota / private mode failures
      }
      return next;
    });
  }, []);

  const toggleSidebar = useCallback(() => {
    setPrefs((prev) => {
      const next = { ...prev, sidebarCollapsed: !prev.sidebarCollapsed };
      try {
        window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
      } catch {
        // Ignore
      }
      return next;
    });
  }, []);

  return {
    prefs,
    resolvedTheme,
    updatePrefs,
    toggleSidebar,
  };
}
