import { cleanup, fireEvent, render, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { WorkspaceProvider, parseRelayDeepLink, useWorkspace } from './state/useWorkspace';
import { RelayPairModal } from './components/RelayPairModal';
import { Sidebar } from './components/Sidebar';
import { TopbarProvider } from './components/TopbarSlot';
import SettingsView from './views/SettingsView';
import type { RelayPairPreview, RelayStatus } from './types/mote';

const BASE_WORKSPACE = {
  notes: [],
  folders: [],
  databases: [],
  property_definitions: [],
  views: [],
  property_values: [],
  templates: [],
  whiteboards: [],
  tags: [],
};

const BASE_PREFS = {
  theme_mode: 'light',
  sidebar_width: 220,
  sidebar_collapsed: true,
  recent_note_ids: [],
  language: 'en',
  startup_open: 'home',
  backspace_to_title: true,
  quick_create_default: 'last',
  last_created_kind: 'note',
  home_view_mode: 'grid',
  home_sort_mode: 'updated',
  manual_order: [],
  onboarding_completed: true,
  opaque_window: false,
  ui_font_scale: 'default',
  page_width: 'standard',
};

const BASE_DESKTOP_SETTINGS = {
  quicknote_hotkey: 'Alt+Space',
  hide_on_close: true,
  auto_localize_images: true,
  auto_check_updates: false,
  show_hidden_in_sidebar: false,
  spellcheck: false,
};

function makeJsonResponse(data: unknown, status = 200) {
  return new Response(JSON.stringify(data), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

function mockElectronDesktop(enabled: boolean) {
  if (!enabled) {
    delete (window as { moteDesktop?: unknown }).moteDesktop;
    return;
  }
  (window as { moteDesktop?: unknown }).moteDesktop = {
    platform: 'darwin',
    isElectron: true,
    getBootstrap: async () => ({
      apiBaseUrl: 'http://127.0.0.1:5230',
      apiToken: 'test-session-token',
      dataDir: '/tmp/mote-test',
      version: '1.0.1-electron',
      platform: 'darwin',
      sidecarBootMs: 12,
      appStartEpochMs: Date.now(),
      sidecarPid: 1234,
    }),
    reportRendererReady: () => {},
    onDeepLink: () => () => {},
    onExternalFileChanged: () => () => {},
    onVaultSwitched: () => () => {},
    onWindowCommand: () => () => {},
    clearMemoryCache: () => {},
    setNativeTheme: async () => {},
    showItemInFolder: async () => {},
  };
}

describe('Peer Relay Deep Link, Pairing Modal & Stealth Settings', () => {
  const origFetch = globalThis.fetch;
  const origEventSource = globalThis.EventSource;
  const origMatchMedia = window.matchMedia;

  beforeEach(() => {
    window.matchMedia = vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }));
    // Stub EventSource so WorkspaceProvider does not open real network sockets in jsdom.
    (globalThis as { EventSource?: unknown }).EventSource = class MockEventSource {
      addEventListener() {}
      close() {}
    };
  });

  afterEach(() => {
    cleanup();
    globalThis.fetch = origFetch;
    (globalThis as { EventSource?: unknown }).EventSource = origEventSource;
    window.matchMedia = origMatchMedia;
    mockElectronDesktop(false);
  });

  it('parses and validates mote://relay deep links strictly', () => {
    expect(parseRelayDeepLink('mote://relay?url=https%3A%2F%2Frelay.example.com%2F&code=pair_12345678')).toEqual({
      endpoint: 'https://relay.example.com',
      code: 'pair_12345678',
    });
    expect(parseRelayDeepLink('mote://relay?url=http%3A%2F%2F127.0.0.1%3A8787%2F&code=AbCdEf12_34')).toEqual({
      endpoint: 'http://127.0.0.1:8787',
      code: 'AbCdEf12_34',
    });
    expect(parseRelayDeepLink('mote://relay?url=http%3A%2F%2Flocalhost%3A8787&code=12345678')).toEqual({
      endpoint: 'http://localhost:8787',
      code: '12345678',
    });
    expect(parseRelayDeepLink('mote://relay?url=http%3A%2F%2F%5B%3A%3A1%5D%3A8787%2F&code=12345678')).toEqual({
      endpoint: 'http://[::1]:8787',
      code: '12345678',
    });
    // Reject invalid schemes, credentials, query/fragment, extra path, or bad codes.
    expect(parseRelayDeepLink('mote://relay?url=http%3A%2F%2Frelay.example.com&code=12345678')).toBeNull();
    expect(parseRelayDeepLink('mote://relay?url=https%3A%2F%2Fuser%3Apass%40relay.example.com&code=12345678')).toBeNull();
    expect(parseRelayDeepLink('mote://relay?url=https%3A%2F%2Frelay.example.com%3Ffoo%3D1&code=12345678')).toBeNull();
    expect(parseRelayDeepLink('mote://relay?url=https%3A%2F%2Frelay.example.com%23frag&code=12345678')).toBeNull();
    expect(parseRelayDeepLink('mote://relay/extra?url=https%3A%2F%2Frelay.example.com&code=12345678')).toBeNull();
    expect(parseRelayDeepLink('mote://relay?url=https%3A%2F%2Frelay.example.com&code=short')).toBeNull();
    expect(parseRelayDeepLink('mote://note/abc123')).toBeNull();
  });

  it('renders 1-step connect in RelayPairModal when workspace has no local user data', async () => {
    const connectBodies: unknown[] = [];
    const preview: RelayPairPreview = {
      endpoint: 'https://relay.example.com',
      endpoint_host: 'relay.example.com',
      valid: true,
      expires_in_seconds: 240,
      remote_label: 'Primary workspace',
      remote_note_count: 8,
      remote_folder_count: 2,
      remote_database_count: 0,
      remote_whiteboard_count: 1,
      remote_entity_count: 11,
      local: {
        has_local_user_data: false,
        user_note_count: 0,
        user_folder_count: 0,
        user_database_count: 0,
        user_whiteboard_count: 0,
        user_entity_count: 0,
        has_demo_only: true,
      },
      has_local_user_data: false,
      has_demo_only: true,
      folder_sync_active: false,
      recommended_mode: 'replace_clean',
    };

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: 'mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/relay/status')) return makeJsonResponse({ enabled: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/prepare')) return makeJsonResponse(preview);
      if (url.endsWith('/api/v1/sync/relay/connect')) {
        connectBodies.push(JSON.parse(String(init?.body || '{}')));
        return makeJsonResponse({
          status: { enabled: true, endpoint: preview.endpoint, endpoint_host: preview.endpoint_host, state: 'idle' },
        });
      }
      return makeJsonResponse({});
    }) as typeof fetch;

    const onClose = vi.fn();
    const { getByRole, queryByRole, getByText } = render(
      <WorkspaceProvider>
        <RelayPairModal
          pair={{ endpoint: 'https://relay.example.com', code: 'pair_code_1234' }}
          onClose={onClose}
        />
      </WorkspaceProvider>,
    );

    await waitFor(() => expect(getByText('Primary workspace')).toBeTruthy());
    expect(queryByRole('radiogroup')).toBeNull();

    fireEvent.click(getByRole('button', { name: /Connect & sync/i }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(connectBodies).toEqual([
      { endpoint: 'https://relay.example.com', code: 'pair_code_1234', mode: 'replace_clean' },
    ]);
  });

  it('renders Merge both / Use remote only selector in RelayPairModal when local user data exists', async () => {
    const connectBodies: unknown[] = [];
    const preview: RelayPairPreview = {
      endpoint: 'https://relay.example.com',
      endpoint_host: 'relay.example.com',
      valid: true,
      remote_note_count: 5,
      remote_folder_count: 1,
      remote_database_count: 0,
      remote_whiteboard_count: 0,
      remote_entity_count: 6,
      local: {
        has_local_user_data: true,
        user_note_count: 3,
        user_folder_count: 1,
        user_database_count: 0,
        user_whiteboard_count: 0,
        user_entity_count: 4,
        has_demo_only: false,
      },
      has_local_user_data: true,
      has_demo_only: false,
      folder_sync_active: false,
      recommended_mode: 'merge',
    };

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: 'mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/relay/status')) return makeJsonResponse({ enabled: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/prepare')) return makeJsonResponse(preview);
      if (url.endsWith('/api/v1/sync/relay/connect')) {
        connectBodies.push(JSON.parse(String(init?.body || '{}')));
        return makeJsonResponse({
          status: { enabled: true, endpoint: preview.endpoint, endpoint_host: preview.endpoint_host, state: 'idle' },
          backup_path: '/tmp/mote/backups/pre-relay-20261217-120000.zip',
        });
      }
      return makeJsonResponse({});
    }) as typeof fetch;

    const onClose = vi.fn();
    const { getByRole, getByText } = render(
      <WorkspaceProvider>
        <RelayPairModal
          pair={{ endpoint: 'https://relay.example.com', code: 'pair_code_5678' }}
          onClose={onClose}
        />
      </WorkspaceProvider>,
    );

    const mergeRadio = await waitFor(() => getByRole('radio', { name: /Merge both/i }));
    const replaceRadio = getByRole('radio', { name: /Use remote only/i });
    expect(mergeRadio.getAttribute('aria-checked')).toBe('true');
    expect(replaceRadio.getAttribute('aria-checked')).toBe('false');
    expect(getByText(/automatic local \.zip backup to backups\//i)).toBeTruthy();

    fireEvent.click(replaceRadio);
    expect(replaceRadio.getAttribute('aria-checked')).toBe('true');

    fireEvent.click(getByRole('button', { name: /Connect & sync/i }));
    await waitFor(() => expect(onClose).toHaveBeenCalledTimes(1));
    expect(connectBodies).toEqual([
      { endpoint: 'https://relay.example.com', code: 'pair_code_5678', mode: 'replace' },
    ]);
  });

  it('keeps Settings -> Sync & Data completely stealth when relay is disconnected', async () => {
    mockElectronDesktop(true);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: 'mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/status')) return makeJsonResponse({ enabled: false, sync_dir: '', locked: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/status')) return makeJsonResponse({ enabled: false, state: 'disabled' });
      if (url.endsWith('/api/v1/update/status')) return makeJsonResponse({ state: 'idle', current_version: '1.0.1', update_available: false });
      return makeJsonResponse({});
    }) as typeof fetch;

    const { container, getByText, queryByTestId } = render(
      <WorkspaceProvider>
        <TopbarProvider>
          <SettingsView initialTab="sync" />
        </TopbarProvider>
      </WorkspaceProvider>,
    );

    await waitFor(() => expect(getByText('Sync folder')).toBeTruthy());
    expect(queryByTestId('peer-relay-section')).toBeNull();
    expect(container.textContent).not.toMatch(/peer relay/i);
  });

  it('renders Peer relay section in Settings -> Sync & Data only when connected inside Electron', async () => {
    mockElectronDesktop(true);
    let relayState: RelayStatus = {
      enabled: true,
      endpoint: 'https://relay.example.com',
      endpoint_host: 'relay.example.com',
      state: 'idle',
      last_sync_at: Date.now() - 5000,
    };
    const actions: string[] = [];

    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: 'mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/status')) return makeJsonResponse({ enabled: false, sync_dir: '', locked: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/status')) return makeJsonResponse(relayState);
      if (url.endsWith('/api/v1/sync/relay/now')) {
        actions.push('sync_now');
        return makeJsonResponse({ status: relayState, report: { pushed_ops: 0, pulled_ops: 0, blobs_pushed: 0, blobs_pulled: 0, cursor: 1 } });
      }
      if (url.endsWith('/api/v1/sync/relay') && init?.method === 'DELETE') {
        actions.push('disconnect');
        relayState = { enabled: false, state: 'disabled' };
        return makeJsonResponse({ status: relayState });
      }
      if (url.endsWith('/api/v1/update/status')) return makeJsonResponse({ state: 'idle', current_version: '1.0.1', update_available: false });
      return makeJsonResponse({});
    }) as typeof fetch;

    const { getByTestId, getByRole, queryByTestId } = render(
      <WorkspaceProvider>
        <TopbarProvider>
          <SettingsView initialTab="sync" />
        </TopbarProvider>
      </WorkspaceProvider>,
    );

    const section = await waitFor(() => getByTestId('peer-relay-section'));
    expect(section.textContent).toContain('Peer relay');
    expect(section.textContent).toContain('relay.example.com');
    // Option A: single-vault connected mode hides local Workspaces and inactive Sync folder
    expect(queryByTestId('local-workspaces-section')).toBeNull();
    expect(queryByTestId('local-workspaces-disclosure')).toBeNull();

    fireEvent.click(getByRole('button', { name: /Sync now/i }));
    await waitFor(() => expect(actions).toContain('sync_now'));

    fireEvent.click(getByRole('button', { name: /Disconnect/i }));
    await waitFor(() => expect(actions).toContain('disconnect'));
    await waitFor(() => expect(queryByTestId('peer-relay-section')).toBeNull());
    // Disconnecting immediately restores local Workspaces section
    await waitFor(() => expect(getByTestId('local-workspaces-section')).toBeTruthy());
  });

  it('collapses local workspaces into a quiet disclosure in Settings when connected with multiple local vaults', async () => {
    mockElectronDesktop(true);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) {
        return makeJsonResponse({
          current: '/tmp/mote',
          current_name: 'mote',
          recent: [
            { path: '/tmp/mote', name: 'mote', last_opened_at: Date.now() },
            { path: '/tmp/work-vault', name: 'Work Vault', last_opened_at: Date.now() - 1000 },
          ],
        });
      }
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/status')) return makeJsonResponse({ enabled: false, sync_dir: '', locked: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/status')) {
        return makeJsonResponse({ enabled: true, endpoint: 'https://relay.example.com', endpoint_host: 'relay.example.com', state: 'idle' });
      }
      if (url.endsWith('/api/v1/update/status')) return makeJsonResponse({ state: 'idle', current_version: '1.0.1', update_available: false });
      return makeJsonResponse({});
    }) as typeof fetch;

    const { getByTestId, queryByText, getByText } = render(
      <WorkspaceProvider>
        <TopbarProvider>
          <SettingsView initialTab="sync" />
        </TopbarProvider>
      </WorkspaceProvider>,
    );

    const disclosure = await waitFor(() => getByTestId('local-workspaces-disclosure'));
    expect(disclosure.textContent).toContain('Local workspaces');
    expect(disclosure.textContent).toContain('2');
    expect(queryByText('Work Vault')).toBeNull();

    fireEvent.click(disclosure.querySelector('button')!);
    await waitFor(() => expect(getByText('Work Vault')).toBeTruthy());
  });

  it('replaces Sidebar local workspace switcher with calm peer relay status pill when connected in Electron', async () => {
    mockElectronDesktop(true);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse({ ...BASE_PREFS, sidebar_collapsed: false });
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: '.mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/relay/status')) {
        return makeJsonResponse({ enabled: true, endpoint: 'https://relay.example.com', endpoint_host: 'relay.example.com', state: 'idle' });
      }
      return makeJsonResponse({});
    }) as typeof fetch;

    function RouteProbe() {
      const { route } = useWorkspace();
      return <div data-testid="route-probe">{`${route.kind}:${route.kind === 'settings' ? route.tab || '' : ''}`}</div>;
    }

    const { getByTestId, queryByTestId } = render(
      <WorkspaceProvider>
        <Sidebar floating={false} />
        <RouteProbe />
      </WorkspaceProvider>,
    );

    const relayPill = await waitFor(() => getByTestId('sidebar-relay-status'));
    expect(relayPill.textContent).toContain('relay.example.com');
    expect(queryByTestId('sidebar-workspace-switcher')).toBeNull();

    fireEvent.click(relayPill);
    await waitFor(() => expect(getByTestId('route-probe').textContent).toBe('settings:sync'));
  });

  it('hides Peer relay section in Settings when outside Electron even if relay status reports enabled', async () => {
    mockElectronDesktop(false);
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith('/api/v1/workspace')) return makeJsonResponse(BASE_WORKSPACE);
      if (url.endsWith('/api/v1/ui-prefs')) return makeJsonResponse(BASE_PREFS);
      if (url.endsWith('/api/v1/desktop/settings')) return makeJsonResponse(BASE_DESKTOP_SETTINGS);
      if (url.endsWith('/api/v1/vaults')) return makeJsonResponse({ current: '/tmp/mote', current_name: 'mote', recent: [] });
      if (url.endsWith('/api/v1/meta')) return makeJsonResponse({ data_dir: '/tmp/mote', version: '1.0.1' });
      if (url.endsWith('/api/v1/sync/status')) return makeJsonResponse({ enabled: false, sync_dir: '', locked: false, state: 'disabled' });
      if (url.endsWith('/api/v1/sync/relay/status')) {
        return makeJsonResponse({ enabled: true, endpoint: 'https://relay.example.com', endpoint_host: 'relay.example.com', state: 'idle' });
      }
      if (url.endsWith('/api/v1/update/status')) return makeJsonResponse({ state: 'idle', current_version: '1.0.1', update_available: false });
      return makeJsonResponse({});
    }) as typeof fetch;

    const { container, getByText, queryByTestId } = render(
      <WorkspaceProvider>
        <TopbarProvider>
          <SettingsView initialTab="sync" />
        </TopbarProvider>
      </WorkspaceProvider>,
    );

    await waitFor(() => expect(getByText('Sync folder')).toBeTruthy());
    expect(queryByTestId('peer-relay-section')).toBeNull();
    expect(container.textContent).not.toMatch(/peer relay/i);
  });
});
