import { type Api, type MeUser, type Prefs, RealtimeClient, type Workspace, localStorageOutbox, WebSocketTransport, wsUrl, canCreateChannels } from '@app/client-sdk';
import { type ReactNode, createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import { type TFn, resolveLocale, setLocale, useT } from '../i18n';
import { api } from './api';
import { applyAppearance, resolveAppearance } from './theme';
import { UserDirectory, useUserVersion } from './users';
import { ToastProvider } from '../components/Toast';
import { closeReadNotifications, isReadIn, notifyFromEvent } from './notifications';
import { trackServerVersion } from './version';
import { drafts } from './drafts';

export interface AppCtx {
  api: Api;
  client: RealtimeClient;
  me: MeUser;
  workspace: Workspace;
  prefs: Prefs;
  users: UserDirectory;
  isAdmin: boolean;
  isOwner: boolean;
  /** a guest account (M14-01): only its own conversations, no channel management */
  isGuest: boolean;
  canCreateChannels: boolean;
  updatePrefs: (patch: Record<string, unknown>) => Promise<void>;
  updateMe: (patch: Parameters<Api['me']['update']>[0]) => Promise<void>;
  reloadWorkspace: () => Promise<void>;
  logout: () => Promise<void>;
  setMe: (u: MeUser) => void;
}

const Ctx = createContext<AppCtx | null>(null);
export function useApp(): AppCtx {
  const c = useContext(Ctx);
  if (!c) throw new Error('useApp outside AppProvider');
  return c;
}
export const AppContextProvider = Ctx.Provider;

const NO_EMOJI: Record<string, string> = {};
const noSub = () => () => {};
/** The workspace's custom emoji, name -> image URL (M14-02); empty outside a signed-in app. */
export function useCustomEmoji(): Record<string, string> {
  const store = (useContext(Ctx)?.client as Partial<RealtimeClient> | undefined)?.store;
  const get = () => store?.getState().customEmoji ?? NO_EMOJI;
  return useSyncExternalStore(store?.subscribe ?? noSub, get, get);
}

export function useStore<T>(client: RealtimeClient, selector: (s: ReturnType<RealtimeClient['store']['getState']>) => T): T {
  const ref = useRef<{ state: unknown; value: T } | null>(null);
  const get = () => {
    const s = client.store.getState();
    if (ref.current && ref.current.state === s) return ref.current.value;
    const v = selector(s);
    ref.current = { state: s, value: v };
    return v;
  };
  return useSyncExternalStore(client.store.subscribe, get, get);
}

export function useUser(id: string | null | undefined) {
  const { users } = useApp();
  useUserVersion(users);
  return users.get(id);
}

export function userName(u: { display_name?: string } | undefined, tt: TFn): string {
  return u?.display_name ?? tt('user.unknown');
}

/** Loads session data, starts the realtime client, applies the appearance. Renders children once ready. */
export function AppProvider({ me: initial, children, onAuthLost }: { me: { user: MeUser; prefs: Prefs; workspace: Workspace }; children: ReactNode; onAuthLost: () => void }) {
  const tt = useT();
  const [me, setMe] = useState(initial.user);
  const [prefs, setPrefs] = useState(initial.prefs);
  const [workspace, setWorkspace] = useState(initial.workspace);
  const users = useMemo(() => { const d = new UserDirectory(api); d.put(initial.user); return d; }, [initial.user]);
  const outbox = useMemo(() => localStorageOutbox(initial.user.id), [initial.user.id]);
  const client = useMemo(
    () => new RealtimeClient({ api, selfUserId: initial.user.id, outbox, createTransport: () => new WebSocketTransport({ url: wsUrl(location) }) }),
    [initial.user.id, outbox],
  );

  // the notify handler is registered once; it reads the current settings through this ref
  const live = useRef({ prefs, workspace, tt });
  live.current = { prefs, workspace, tt };
  useEffect(() => {
    const off = [
      client.events.on('sessionExpired', onAuthLost),
      client.events.on('serverVersion', trackServerVersion),
      client.events.on('notify', (n) => notifyFromEvent(n, { users, prefs: live.current.prefs, workspace: live.current.workspace, tt: live.current.tt, selfId: initial.user.id }, { isRead: (t) => isReadIn(client.store.getState(), t) })),
      client.store.subscribe(() => closeReadNotifications((t) => isReadIn(client.store.getState(), t))),
      drafts.attach(api.me, client, initial.user.id),
    ];
    client.start();
    const online = () => client.reconnectNow();
    window.addEventListener('online', online);
    return () => { off.forEach((f) => f()); window.removeEventListener('online', online); client.stop(); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client]);

  // appearance + language follow the prefs (user > workspace > brand)
  useEffect(() => {
    applyAppearance(resolveAppearance(prefs.ui, workspace));
    setLocale(resolveLocale(me.locale));
  }, [prefs.ui, workspace, me.locale]);
  useEffect(() => {
    if ((prefs.ui?.mode ?? 'system') !== 'system' || typeof matchMedia !== 'function') return;
    const mq = matchMedia('(prefers-color-scheme: dark)');
    const f = () => applyAppearance(resolveAppearance(prefs.ui, workspace));
    mq.addEventListener('change', f);
    return () => mq.removeEventListener('change', f);
  }, [prefs.ui, workspace]);

  const updatePrefs = useCallback(async (patch: Record<string, unknown>) => {
    const next = await api.me.updatePrefs(patch);
    setPrefs(next);
  }, []);
  const updateMe = useCallback(async (patch: Parameters<Api['me']['update']>[0]) => {
    const u = await api.me.update(patch);
    setMe((old) => ({ ...old, ...u }));
    users.put(u);
  }, [users]);
  const reloadWorkspace = useCallback(async () => setWorkspace(await api.workspace()), []);
  const logout = useCallback(async () => {
    try { await api.auth.logout(); } catch { /* already gone */ }
    // signing out on purpose: unsent messages must not stay on a shared computer
    client.discardOutbox(); // stops, and no late answer can save the outbox again
    outbox.clear();
    drafts.clearAll();
    onAuthLost();
  }, [onAuthLost, client, outbox]);

  const value: AppCtx = {
    api, client, me, workspace, prefs, users, updatePrefs, updateMe, reloadWorkspace, logout, setMe,
    isAdmin: me.role === 'admin' || me.role === 'owner', isOwner: me.role === 'owner', isGuest: me.role === 'guest',
    canCreateChannels: canCreateChannels(workspace.policies.can_create_channels, me.role),
  };
  return <Ctx.Provider value={value}><ToastProvider>{children}</ToastProvider></Ctx.Provider>;
}
