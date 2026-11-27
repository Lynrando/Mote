import { useCallback, useEffect, useState } from 'react';

export type ThemeMode = 'light' | 'dark' | 'system';
export type TypographyTheme = 'feishu' | 'craft';
export type FontSizeOption = 'sm' | 'md' | 'lg';
export type HomeViewMode = 'card' | 'list';

export interface UserPreferences {
  theme: ThemeMode;
  typography: TypographyTheme;
  fontSize: FontSizeOption;
  widePage: boolean;
  sidebarCollapsed: boolean;
  sidebarWidth: number;
  homeViewMode: HomeViewMode;
}

const STORAGE_KEY = 'mote_prefs_v2';

const DEFAULT_PREFS: UserPreferences = {
  theme: 'system',
  typography: 'feishu',
  fontSize: 'md',
  widePage: false,
  sidebarCollapsed: false,
  sidebarWidth: 264,
  homeViewMode: 'card',
};

const FONT_SIZE_PX: Record<TypographyTheme, Record<FontSizeOption, string>> = {
  feishu: { sm: '15px', md: '16px', lg: '17.5px' },
  craft: { sm: '14px', md: '15px', lg: '16.5px' },
};

export function clampSidebarWidth(w: number): number {
  if (!Number.isFinite(w)) return DEFAULT_PREFS.sidebarWidth;
  return Math.max(220, Math.min(420, Math.round(w)));
}

function loadPreferences(): UserPreferences {
  if (typeof window === 'undefined') return DEFAULT_PREFS;
  try {
    const raw = window.localStorage.getItem(STORAGE_KEY);
    if (!raw) return DEFAULT_PREFS;
    const parsed = JSON.parse(raw) as Partial<UserPreferences>;
    return {
      theme:
        parsed.theme === 'light' || parsed.theme === 'dark' || parsed.theme === 'system'
          ? parsed.theme
          : DEFAULT_PREFS.theme,
      typography:
        parsed.typography === 'feishu' || parsed.typography === 'craft'
          ? parsed.typography
          : DEFAULT_PREFS.typography,
      fontSize:
        parsed.fontSize === 'sm' || parsed.fontSize === 'md' || parsed.fontSize === 'lg'
          ? parsed.fontSize
          : DEFAULT_PREFS.fontSize,
      widePage: Boolean(parsed.widePage),
      sidebarCollapsed: Boolean(parsed.sidebarCollapsed),
      sidebarWidth:
        typeof parsed.sidebarWidth === 'number'
          ? clampSidebarWidth(parsed.sidebarWidth)
          : DEFAULT_PREFS.sidebarWidth,
      homeViewMode:
        parsed.homeViewMode === 'card' || parsed.homeViewMode === 'list'
          ? parsed.homeViewMode
          : DEFAULT_PREFS.homeViewMode,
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
      root.classList.remove('light');
      root.style.colorScheme = 'dark';
    } else {
      root.classList.remove('dark');
      root.classList.add('light');
      root.style.colorScheme = 'light';
    }

    root.dataset.typography = prefs.typography;
    root.style.setProperty('--editor-font-size', FONT_SIZE_PX[prefs.typography][prefs.fontSize]);
    root.style.setProperty('--editor-max-width', prefs.widePage ? '1120px' : '820px');

    const metaTheme = document.querySelector('meta[name="theme-color"]');
    if (metaTheme) {
      metaTheme.setAttribute('content', resolvedTheme === 'dark' ? '#141415' : '#eff0f1');
    }
  }, [resolvedTheme, prefs.typography, prefs.fontSize, prefs.widePage]);

  const persist = (next: UserPreferences) => {
    try {
      window.localStorage.setItem(STORAGE_KEY, JSON.stringify(next));
    } catch {
      // Ignore storage quota errors
    }
  };

  const updatePrefs = useCallback((patch: Partial<UserPreferences>) => {
    setPrefs((prev) => {
      const next: UserPreferences = {
        ...prev,
        ...patch,
        sidebarWidth:
          patch.sidebarWidth !== undefined
            ? clampSidebarWidth(patch.sidebarWidth)
            : prev.sidebarWidth,
      };
      persist(next);
      return next;
    });
  }, []);

  const toggleSidebar = useCallback(() => {
    setPrefs((prev) => {
      const next = { ...prev, sidebarCollapsed: !prev.sidebarCollapsed };
      persist(next);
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
