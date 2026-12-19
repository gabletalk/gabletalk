import type { Api, MeUser, Prefs, RealtimeClient, Workspace } from '@app/client-sdk';
import { type ReactNode } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { AppContextProvider, type AppCtx } from '../src/lib/app';
import { ToastProvider } from '../src/components/Toast';

export const workspace = {
  name: 'Acme', logo_url: null, default_theme: null, default_density: null,
  policies: { group_dm_max_members: 8, max_upload_bytes: 1048576, edit_window_s: null, delete_window_s: null, mention_all_scope: 'everyone', mention_confirm_threshold: 50, can_create_channels: true },
  compliance_notice: null, modules: [],
} as Workspace;

export function ctx(role: 'member' | 'admin' | 'owner' | 'guest', api: Partial<Record<string, unknown>> = {}): AppCtx {
  const me = { id: 'u-me', display_name: 'Me', role } as unknown as MeUser;
  return {
    api: api as unknown as Api, client: {} as RealtimeClient, me, workspace, prefs: {} as Prefs,
    users: {} as AppCtx['users'], isAdmin: role === 'admin' || role === 'owner', isOwner: role === 'owner', isGuest: role === 'guest',
    canCreateChannels: role !== 'guest',
    updatePrefs: async () => {}, updateMe: async () => {}, reloadWorkspace: async () => {}, logout: async () => {}, setMe: () => {},
  };
}

export function Wrap({ children, value, path = '/' }: { children: ReactNode; value?: AppCtx; path?: string }) {
  const inner = <ToastProvider>{children}</ToastProvider>;
  return <MemoryRouter initialEntries={[path]}>{value ? <AppContextProvider value={value}>{inner}</AppContextProvider> : inner}</MemoryRouter>;
}
