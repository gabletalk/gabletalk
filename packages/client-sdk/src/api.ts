import { HttpClient, type HttpOptions, type RequestOptions } from './http.js';
import { fromServerPrefs, toServerPatch } from './prefs.js';
import type * as T from './types.js';

type Q = RequestOptions['query'];
const enc = encodeURIComponent;

/** Thin typed wrapper over the HTTP API (packages/protocol/openapi.yaml). One method per endpoint, no hidden behaviour. */
export class Api {
  readonly http: HttpClient;
  private readonly base: string;
  constructor(opts: HttpOptions = {}) {
    this.http = new HttpClient({ baseUrl: '', ...opts });
    this.base = opts.baseUrl ?? '';
  }
  private v1 = '/api/v1';
  private get = <R>(p: string, query?: Q) => this.http.request<R>('GET', this.v1 + p, { query });
  private post = <R>(p: string, body?: unknown, idempotent = false) => this.http.request<R>('POST', this.v1 + p, { body: body ?? undefined, idempotent });
  private put = <R>(p: string, body?: unknown) => this.http.request<R>('PUT', this.v1 + p, { body });
  private patch = <R>(p: string, body?: unknown) => this.http.request<R>('PATCH', this.v1 + p, { body });
  private del = <R>(p: string) => this.http.request<R>('DELETE', this.v1 + p);

  /**
   * Calls an endpoint under /api/v1 that this SDK has no method for, such as one added by an
   * optional server module. Same auth, CSRF, retries and errors as every other call.
   */
  request = <R>(method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, body?: unknown) =>
    this.http.request<R>(method, this.v1 + path, method === 'GET' || method === 'DELETE' ? {} : { body: body ?? undefined });

  auth = {
    login: (b: { email: string; password: string; device_label?: string }) => this.post<T.LoginResult>('/auth/login', { client: 'web', ...b }),
    loginTotp: (b: { challenge: string; code?: string; recovery_code?: string }) => this.post<T.LoginResult>('/auth/login/totp', b),
    logout: () => this.post<void>('/auth/logout'),
    sessions: () => this.get<{ items: T.SessionInfo[] }>('/auth/sessions'),
    revokeSession: (id: string) => this.del<void>(`/auth/sessions/${id}`),
    revokeOthers: () => this.post<{ revoked: number }>('/auth/sessions/revoke-others'),
    changePassword: (b: { current_password: string; new_password: string }) => this.post<void>('/auth/password/change', b),
    forgotPassword: (email: string) => this.post<void>('/auth/password/forgot', { email }),
    resetPassword: (b: { token: string; new_password: string }) => this.post<void>('/auth/password/reset', b),
    invite: (token: string) => this.get<{ workspace_name: string; email: string | null; role: T.Role }>(`/invites/${enc(token)}`),
    acceptInvite: (token: string, b: { display_name: string; password: string; email?: string; timezone?: string }) =>
      this.post<T.LoginResult>(`/invites/${enc(token)}/accept`, { client: 'web', ...b }),
    twoFactor: () => this.get<{ enabled: boolean; enabled_at: string | null; recovery_codes_remaining: number; required: boolean }>('/auth/2fa'),
    twoFactorSetup: () => this.post<{ secret: string; otpauth_uri: string }>('/auth/2fa/setup'),
    twoFactorEnable: (code: string) => this.post<{ recovery_codes: string[] }>('/auth/2fa/enable', { code }),
    twoFactorDisable: (b: { password: string; code: string }) => this.post<void>('/auth/2fa/disable', b),
    recoveryCodes: (b: { password: string; code: string }) => this.post<{ recovery_codes: string[] }>('/auth/2fa/recovery-codes', b),
  };

  workspacePublic = () => this.get<{ name: string; logo_url: string | null; auth_methods: string[]; join_by_domain: boolean }>('/workspace/public');
  workspace = () => this.get<T.Workspace>('/workspace');

  /** OAuth consent for AI apps (MCP): the page at /connect/authorize. */
  oauth = {
    request: (id: string) => this.get<{ request: T.OAuthRequestInfo }>(`/oauth/requests/${enc(id)}`),
    /** Returns where the browser goes next: the AI app's redirect URI with a one-time code. */
    approve: (id: string) => this.post<{ redirect_to: string }>(`/oauth/requests/${enc(id)}/approve`),
    deny: (id: string) => this.post<{ redirect_to: string }>(`/oauth/requests/${enc(id)}/deny`),
  };

  /** The employee's own AI apps and personal tokens (MCP). */
  aiApps = {
    list: () => this.get<{ apps: T.AIAppGrant[]; personal_tokens: T.PersonalToken[] }>('/me/ai-apps'),
    disconnect: (id: string) => this.del<void>(`/me/ai-apps/${enc(id)}`),
    calls: (q: { cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.MCPCallEntry>>('/me/ai-apps/calls', q),
    /** The secret is returned once. */
    createToken: (b: { name: string; scopes: T.MCPScope[]; expires_in_days: number }) => this.post<{ token: T.PersonalToken; secret: string }>('/me/personal-tokens', b),
    revokeToken: (id: string) => this.del<void>(`/me/personal-tokens/${enc(id)}`),
  };

  me = {
    get: async () => { const r = await this.get<T.MeResponse>('/me'); return { ...r, prefs: fromServerPrefs(r.prefs as unknown as Record<string, unknown>) }; },
    update: (b: Partial<{ display_name: string; title: string | null; avatar_file_id: string | null; timezone: string; locale: string }>) =>
      this.patch<{ user: T.MeUser }>('/me', b).then((r) => r.user), // PATCH /me answers {"user": ...}
    prefs: async () => fromServerPrefs(await this.get<Record<string, unknown>>('/me/prefs')),
    updatePrefs: async (b: Record<string, unknown>) => {
      const patch = toServerPatch(b);
      // Nothing for the server (device-only keys): return the current state instead of an empty PATCH.
      const raw = Object.keys(patch).length ? await this.patch<Record<string, unknown>>('/me/prefs', patch) : await this.get<Record<string, unknown>>('/me/prefs');
      return fromServerPrefs((raw as { prefs?: Record<string, unknown> }).prefs ?? raw);
    },
    setDnd: (b: { minutes?: number; until?: string }) => this.put<{ dnd_until: string; dnd_active: boolean }>('/me/dnd', b),
    clearDnd: () => this.del<void>('/me/dnd'),
    setPresence: (mode: 'auto' | 'away') => this.put<{ mode: string }>('/me/presence', { mode }),
    setStatus: (b: { emoji?: string; text?: string; expires_at?: string | null }) => this.put<{ custom_status: T.CustomStatus }>('/me/status', b),
    clearStatus: () => this.del<void>('/me/status'),
    drafts: () => this.get<{ items: T.Draft[] }>('/me/drafts'),
    /** An empty body removes the draft (the server answers 204). */
    putDraft: (streamId: string, body: string) => this.put<{ draft: T.Draft } | undefined>(`/me/drafts/${enc(streamId)}`, { body }),
    deleteDraft: (streamId: string) => this.del<void>(`/me/drafts/${enc(streamId)}`),
    sections: () => this.get<{ items: T.SidebarSection[] }>('/me/sidebar/sections'),
    createSection: (name: string) => this.post<{ section: T.SidebarSection }>('/me/sidebar/sections', { name }),
    renameSection: (id: string, name: string) => this.patch<{ section: T.SidebarSection }>(`/me/sidebar/sections/${enc(id)}`, { name }),
    orderSections: (ids: string[]) => this.put<{ items: T.SidebarSection[] }>('/me/sidebar/sections/order', { ids }),
    deleteSection: (id: string) => this.del<void>(`/me/sidebar/sections/${enc(id)}`),
    threads: (q: { unread_only?: boolean; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.ThreadListItem>>('/me/threads', q),
    mentions: (q: { cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.SearchHit>>('/me/mentions', q),
    saved: (q: { state?: 'open' | 'done'; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.SavedItem>>('/me/saved', q),
    savedIds: () => this.get<{ message_ids: string[]; reminders: Array<{ message_id: string } & T.SavedReminder> }>('/me/saved/ids'),
    /** remind_at: a time sets the reminder, null cancels it, undefined keeps it */
    save: (messageId: string, remind_at?: string | null) => this.put<{ item: T.SavedItem }>(`/me/saved/${messageId}`, remind_at === undefined ? {} : { remind_at }),
    updateSaved: (messageId: string, b: { done?: boolean; remind_at?: string | null }) => this.patch<{ item: T.SavedItem }>(`/me/saved/${messageId}`, b),
    unsave: (messageId: string) => this.del<void>(`/me/saved/${messageId}`),
  };

  users = {
    list: (q: { q?: string; ids?: string[]; cursor?: string | null; limit?: number; include_deactivated?: boolean } = {}) =>
      this.get<T.Page<T.User>>('/users', { ...q, ids: q.ids?.join(',') }),
    get: (id: string) => this.get<T.User>(`/users/${id}`),
  };

  presence = (ids: string[]) => this.get<{ items: Array<{ user_id: string; status: 'online' | 'away' | 'offline'; dnd_active: boolean; custom_status?: T.CustomStatus | null }> }>('/presence', { user_ids: ids.join(',') });

  conversations = {
    browse: (q: { q?: string; sort?: 'members' | 'recent'; joined?: 'all' | 'not_joined'; include_archived?: boolean; cursor?: string | null; limit?: number } = {}) =>
      this.get<{ items: Array<{ conversation: T.Conversation; is_member: boolean }>; next_cursor: string | null; has_more: boolean }>('/conversations/browse', q),
    create: (b: { type: T.ConversationType; name?: string; topic?: string; description?: string; user_ids?: string[]; user_id?: string }) =>
      this.post<{ conversation: T.Conversation; membership: T.Membership }>('/conversations', b, true),
    get: (id: string) => this.get<{ conversation: T.Conversation; membership: T.Membership | null; retention?: T.ConversationRetention }>(`/conversations/${id}`),
    update: (id: string, b: { name?: string; topic?: string; description?: string }) => this.patch<T.Conversation>(`/conversations/${id}`, b),
    join: (id: string) => this.post<{ conversation: T.Conversation; membership: T.Membership }>(`/conversations/${id}/join`),
    leave: (id: string) => this.post<void>(`/conversations/${id}/leave`),
    members: (id: string, q: { q?: string; cursor?: string | null; limit?: number } = {}) =>
      this.get<T.Page<{ user_id: string; role: 'member' | 'manager'; joined_at: string }>>(`/conversations/${id}/members`, q),
    addMembers: (id: string, user_ids: string[]) => this.post<{ added: string[] }>(`/conversations/${id}/members`, { user_ids }),
    removeMember: (id: string, userId: string) => this.del<void>(`/conversations/${id}/members/${userId}`),
    setMemberRole: (id: string, userId: string, role: 'member' | 'manager') => this.patch<{ user_id: string; role: string }>(`/conversations/${id}/members/${userId}`, { role }),
    archive: (id: string) => this.post<T.Conversation>(`/conversations/${id}/archive`),
    unarchive: (id: string) => this.post<T.Conversation>(`/conversations/${id}/unarchive`),
    convert: (id: string, name: string) => this.post<T.Conversation>(`/conversations/${id}/convert`, { name }),
    updateMembership: (id: string, b: Partial<{ notify_level: T.NotifyLevel; muted: boolean; starred: boolean; hidden: boolean; section_id: string | null }>) => this.patch<T.Membership>(`/conversations/${id}/membership`, b),
    read: (id: string, last_read_seq: number) => this.post<{ last_read_seq: number; unread_count: number; mention_count: number }>(`/conversations/${id}/read`, { last_read_seq }),
    unread: (id: string, from_seq: number) => this.post<{ last_read_seq: number; unread_count: number; mention_count: number }>(`/conversations/${id}/unread`, { from_seq }),
    files: (id: string, q: { cursor?: string | null; limit?: number; mime_prefix?: string } = {}) => this.get<T.Page<T.FileRef & { message_id: string }>>(`/conversations/${id}/files`, q),
    pins: (id: string) => this.get<{ items: T.Message[] }>(`/conversations/${id}/pins`),
    pin: (id: string, messageId: string) => this.put<void>(`/conversations/${id}/pins/${messageId}`),
    unpin: (id: string, messageId: string) => this.del<void>(`/conversations/${id}/pins/${messageId}`),
    /** Run a slash command: command without the leading /, text is what follows it. */
    runCommand: (id: string, b: { command: string; text?: string; thread_root_id?: string }) => this.post<T.CommandResult>(`/conversations/${id}/commands`, b),
  };

  messages = {
    send: (conversationId: string, b: { client_msg_no: string; body: string; file_ids?: string[]; confirm_mention_all?: boolean }) =>
      this.post<{ message: T.Message; stream: T.StreamInfo }>(`/conversations/${conversationId}/messages`, b),
    get: (id: string) => this.get<{ message: T.Message } | T.Message>(`/messages/${id}`),
    edit: (id: string, body: string) => this.patch<{ message: T.Message } | T.Message>(`/messages/${id}`, { body }),
    delete: (id: string) => this.del<void>(`/messages/${id}`),
    forward: (id: string, b: { conversation_id: string; client_msg_no: string; comment?: string; confirm_private?: boolean; confirm_mention_all?: boolean }) =>
      this.post<{ message: T.Message; stream: T.StreamInfo }>(`/messages/${id}/forward`, b),
    list: (conversationId: string, q: { before_seq?: number; after_seq?: number; around_seq?: number; limit?: number } = {}) =>
      this.get<T.MessagePage>(`/conversations/${conversationId}/messages`, q),
    events: (conversationId: string, q: { after_version: number; limit?: number }) => this.get<T.EventsPage>(`/conversations/${conversationId}/events`, q),
    react: (id: string, emoji: string) => this.put<void>(`/messages/${id}/reactions/${enc(emoji)}`),
    unreact: (id: string, emoji: string) => this.del<void>(`/messages/${id}/reactions/${enc(emoji)}`),
    reactions: (id: string) => this.get<{ items: Array<{ emoji: string; count: number; users: Array<{ user_id: string }> }> }>(`/messages/${id}/reactions`),
  };

  threads = {
    reply: (root: string, b: { client_msg_no: string; body: string; file_ids?: string[]; also_to_channel?: boolean; confirm_mention_all?: boolean }) =>
      this.post<{ message: T.Message; broadcast_message?: T.Message; thread: T.ThreadInfo }>(`/threads/${root}/messages`, b),
    get: (root: string) => this.get<{ root_message: T.Message; thread: T.ThreadInfo; membership: T.ThreadMembership }>(`/threads/${root}`),
    list: (root: string, q: { before_seq?: number; after_seq?: number; around_seq?: number; limit?: number } = {}) => this.get<T.MessagePage>(`/threads/${root}/messages`, q),
    events: (root: string, q: { after_version: number; limit?: number }) => this.get<T.EventsPage>(`/threads/${root}/events`, q),
    follow: (root: string, following: boolean) => this.put<T.ThreadMembership>(`/threads/${root}/follow`, { following }),
    read: (root: string, last_read_seq: number) => this.post<{ last_read_seq: number; unread_count: number }>(`/threads/${root}/read`, { last_read_seq }),
  };

  emoji = {
    list: () => this.get<{ items: T.CustomEmoji[] }>('/emoji'),
  };

  commands = {
    /** Built-in commands first, then custom ones (none for guests). Run one with conversations.runCommand. */
    list: () => this.get<{ items: T.CommandInfo[] }>('/commands'),
  };

  files = {
    upload: (file: Blob & { name?: string }, purpose: 'attachment' | 'avatar' | 'logo' = 'attachment', signal?: AbortSignal) => {
      const form = new FormData();
      form.append('purpose', purpose);
      form.append('file', file, file.name);
      return this.http.request<T.UploadedFile>('POST', `${this.v1}/files`, { form, idempotent: true, signal });
    },
    info: (id: string) => this.get<T.FileInfo>(`/files/${id}`),
    /** Stable URLs checked against the session, cacheable by the browser for a year: use
     *  these for <img>. `thumb` 404s until the thumbnail exists; `inline` is the file itself. */
    thumbUrl: (id: string) => `${this.base}${this.v1}/files/${encodeURIComponent(id)}/thumb`,
    inlineUrl: (id: string) => `${this.base}${this.v1}/files/${encodeURIComponent(id)}/inline`,
  };

  sync = {
    conversations: (q: { cursor: string | number; limit?: number }) => this.get<T.SyncPage<T.SyncConversationItem>>('/sync/conversations', q),
    threads: (q: { cursor: string | number; limit?: number }) => this.get<T.SyncPage<T.ThreadListItem>>('/sync/threads', q),
  };

  search = {
    messages: (q: { q: string; in?: string[]; from?: string; created_after?: string; created_before?: string; has_file?: boolean; cursor?: string | null; limit?: number }) =>
      this.get<{ items: T.SearchHit[]; next_cursor: string | null; has_more: boolean }>('/search/messages', q),
    quick: (q: string, limit = 10) =>
      this.get<{ conversations: Array<{ conversation: T.Conversation; is_member: boolean }>; users: T.User[] }>('/search/quick', { q, limit }),
  };

  webhooks = {
    list: (q: { cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.WebhookRec>>('/webhooks', q),
    create: (b: { conversation_id: string; name: string; display_name: string; avatar_file_id?: string }) => this.post<{ webhook: T.WebhookRec; url: string }>('/webhooks', b, true),
    update: (id: string, b: { name?: string; display_name?: string }) => this.patch<T.WebhookRec>(`/webhooks/${id}`, b),
    rotate: (id: string) => this.post<{ webhook: T.WebhookRec; url: string }>(`/webhooks/${id}/rotate`),
    revoke: (id: string) => this.post<void>(`/webhooks/${id}/revoke`),
  };

  admin = {
    emoji: () => this.get<{ items: T.AdminCustomEmoji[]; limit: number }>('/admin/emoji'),
    addEmoji: (name: string, file: Blob & { name?: string }) => {
      const form = new FormData();
      form.append('name', name);
      form.append('file', file, file.name);
      return this.http.request<{ emoji: T.CustomEmoji }>('POST', `${this.v1}/admin/emoji`, { form });
    },
    deleteEmoji: (name: string) => this.del<void>(`/admin/emoji/${enc(name)}`),
    // bot accounts and API tokens
    bots: () => this.get<{ items: T.Bot[] }>('/admin/bots'),
    createBot: (b: { display_name: string; description?: string }) => this.post<{ bot: T.Bot }>('/admin/bots', b),
    updateBot: (id: string, b: { display_name?: string; description?: string }) => this.patch<{ bot: T.Bot }>(`/admin/bots/${id}`, b),
    deactivateBot: (id: string) => this.del<void>(`/admin/bots/${id}`),
    reactivateBot: (id: string) => this.post<{ bot: T.Bot }>(`/admin/bots/${id}/reactivate`),
    /** The secret is returned once; only its hash is stored. */
    createBotToken: (id: string, b: { name: string; scopes: T.BotScope[] }) => this.post<{ token: T.BotToken; secret: string }>(`/admin/bots/${id}/tokens`, b),
    revokeBotToken: (id: string, tokenId: string) => this.del<void>(`/admin/bots/${id}/tokens/${tokenId}`),
    // outbound events
    eventSubscriptions: (botId?: string) => this.get<{ items: T.EventSubscription[]; event_types: T.EventType[] }>('/admin/event-subscriptions', { bot_id: botId }),
    /** The signing secret is returned once. */
    createEventSubscription: (b: { bot_id: string; url: string; event_types: T.EventType[] }) =>
      this.post<{ subscription: T.EventSubscription; secret: string }>('/admin/event-subscriptions', b),
    updateEventSubscription: (id: string, b: { url?: string; event_types?: T.EventType[]; enabled?: boolean }) =>
      this.patch<{ subscription: T.EventSubscription }>(`/admin/event-subscriptions/${id}`, b),
    deleteEventSubscription: (id: string) => this.del<void>(`/admin/event-subscriptions/${id}`),
    rotateEventSecret: (id: string) => this.post<{ secret: string }>(`/admin/event-subscriptions/${id}/rotate-secret`),
    pingEventSubscription: (id: string) =>
      this.post<{ delivered: boolean; status_code: number | null; error: string | null; event_id: string }>(`/admin/event-subscriptions/${id}/ping`),
    eventDeliveries: (id: string, q: { state?: 'pending' | 'delivered' | 'failed'; cursor?: string | null; limit?: number } = {}) =>
      this.get<T.Page<T.EventDelivery>>(`/admin/event-subscriptions/${id}/deliveries`, q),
    // slash commands
    slashCommands: () => this.get<{ items: T.SlashCommand[]; builtin: string[] }>('/admin/slash-commands'),
    /** The signing secret is returned once. */
    createSlashCommand: (b: { bot_id: string; name: string; url: string; description?: string; usage_hint?: string }) =>
      this.post<{ command: T.SlashCommand; secret: string }>('/admin/slash-commands', b),
    updateSlashCommand: (id: string, b: { url?: string; description?: string; usage_hint?: string; enabled?: boolean }) =>
      this.patch<{ command: T.SlashCommand }>(`/admin/slash-commands/${id}`, b),
    deleteSlashCommand: (id: string) => this.del<void>(`/admin/slash-commands/${id}`),
    rotateSlashCommandSecret: (id: string) => this.post<{ secret: string }>(`/admin/slash-commands/${id}/rotate-secret`),
    /** Message retention (owner only). A change that keeps less is refused with RETENTION_CONFIRM_REQUIRED
     *  (details: messages, files, effective_at) until sent again with confirm. */
    retention: () => this.get<T.RetentionSettings>('/admin/retention'),
    setRetention: (keepDays: number | null, confirm = false) => this.put<{ policy: T.RetentionPolicy }>('/admin/retention', { keep_days: keepDays, confirm }),
    setChannelRetention: (id: string, keepDays: number | null, confirm = false) =>
      this.put<{ policy: T.RetentionPolicy }>(`/admin/retention/conversations/${id}`, { keep_days: keepDays, confirm }),
    /** Put a channel back on the workspace policy. */
    clearChannelRetention: (id: string, confirm = false) =>
      this.del<{ policy: T.RetentionPolicy }>(`/admin/retention/conversations/${id}${confirm ? '?confirm=true' : ''}`),
    dashboard: (range: '7d' | '30d' = '7d', tz?: string) =>
      this.get<{
        members: { total: number; active_in_range: number; deactivated: number; new_in_range: number };
        messages: { total: number; in_range: number; previous_range: number };
        /** One row per calendar day in `tz`, oldest first; the last row is today. Text messages only. */
        series: Array<{ date: string; messages: number; active_senders: number }>;
        tz: string;
        storage: { files_bytes: number; driver: string };
        health: { database: string; storage: string; version: string; jobs: { queued: number; dead: number } };
        email: { configured: boolean };
      }>('/admin/dashboard', { range, tz }),
    dashboardExport: async (range: '7d' | '30d' = '7d', tz?: string) => {
      const res = await this.http.request<Response>('GET', `${this.v1}/admin/dashboard/export`, { query: { range, tz }, raw: true });
      return res.text();
    },
    jobs: (q: { state?: 'queued' | 'dead'; cursor?: string | null; limit?: number } = {}) =>
      this.get<T.Page<{ id: string; kind: string; attempts: number; last_error: string | null; run_at: string }>>('/admin/jobs', q),
    retryJob: (id: string) => this.post<void>(`/admin/jobs/${id}/retry`),
    retryAllJobs: () => this.post<{ retried: number }>('/admin/jobs/retry-all'),
    members: (q: { q?: string; role?: string; status?: string; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.AdminMember>>('/admin/members', q),
    inviteByEmail: (b: { emails: string[]; role?: T.Role; expires_in_s?: number; channel_ids?: string[] }) => this.post<{ invites: T.AdminInvite[] }>('/admin/members/invite', b, true),
    createInvite: (b: { email?: string | null; role?: T.Role; expires_in_s?: number; max_uses?: number; channel_ids?: string[] }) => this.post<{ invite: T.AdminInvite; url: string }>('/admin/invites', b, true),
    invites: (q: { state?: string; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.AdminInvite>>('/admin/invites', q),
    revokeInvite: (id: string) => this.del<void>(`/admin/invites/${id}`),
    setRole: (id: string, role: T.Role) => this.patch<T.User>(`/admin/members/${id}`, { role }),
    deactivate: (id: string) => this.post<void>(`/admin/members/${id}/deactivate`),
    reactivate: (id: string) => this.post<void>(`/admin/members/${id}/reactivate`),
    reset2fa: (id: string) => this.post<void>(`/admin/members/${id}/2fa/reset`),
    revokeSessions: (id: string) => this.post<{ revoked: number }>(`/admin/members/${id}/sessions/revoke`),
    sendReset: (id: string) => this.post<void>(`/admin/members/${id}/password/reset`),
    resetLink: (id: string) => this.post<{ url: string; expires_at: string }>(`/admin/members/${id}/password/reset-link`, undefined, true),
    anonymize: (id: string) => this.post<void>(`/admin/members/${id}/anonymize`),
    conversations: (q: { type?: 'public_channel' | 'private_channel'; q?: string; archived?: boolean; cursor?: string | null; limit?: number } = {}) =>
      this.get<T.Page<Partial<T.Conversation> & { id: string; type: T.ConversationType }>>('/admin/conversations', q),
    archive: (id: string) => this.post<void>(`/admin/conversations/${id}/archive`),
    unarchive: (id: string) => this.post<void>(`/admin/conversations/${id}/unarchive`),
    makePrivate: (id: string) => this.post<T.Conversation>(`/admin/conversations/${id}/make-private`),
    setDefault: (id: string, is_default: boolean) => this.patch<T.Conversation>(`/admin/conversations/${id}`, { is_default }),
    settings: () => this.get<T.AdminSettings>('/admin/settings'),
    updateSettings: (b: Partial<T.AdminSettings>) => this.patch<T.AdminSettings>('/admin/settings', b),
    security: () => this.get<T.AdminSecurity>('/admin/security'),
    updateSecurity: (b: Partial<T.AdminSecurity>) => this.patch<T.AdminSecurity>('/admin/security', b),
    // third-party services (owner only)
    smtp: () => this.get<T.SMTPSettings>('/admin/services/smtp'),
    saveSMTP: (b: T.SMTPInput) => this.put<T.SMTPSettings>('/admin/services/smtp', b),
    testSMTP: (b: T.SMTPInput) => this.post<{ ok: boolean }>('/admin/services/smtp/test', b),
    deleteSMTP: () => this.del<void>('/admin/services/smtp'),
    storageBackends: () => this.get<{ editable: boolean; items: T.StorageBackend[] }>('/admin/storage/backends'),
    createStorageBackend: (b: T.StorageBackendInput) => this.post<T.StorageBackend>('/admin/storage/backends', b),
    testStorageBackend: (b: T.StorageBackendInput & { id?: string }) => this.post<{ ok: boolean }>('/admin/storage/backends/test', b),
    updateStorageBackend: (id: string, b: T.StorageBackendInput) => this.patch<T.StorageBackend>(`/admin/storage/backends/${id}`, b),
    activateStorageBackend: (id: string) => this.post<T.StorageBackend>(`/admin/storage/backends/${id}/activate`),
    deleteStorageBackend: (id: string) => this.del<void>(`/admin/storage/backends/${id}`),
    webhooks: (q: { conversation_id?: string; state?: 'active' | 'revoked'; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.WebhookRec>>('/admin/webhooks', q),
    revokeWebhook: (id: string) => this.post<void>(`/admin/webhooks/${id}/revoke`),
    webhookCalls: (id: string, q: { cursor?: string | null; limit?: number } = {}) =>
      this.get<T.Page<{ at: string; status_code: number; error_code: string | null; ip_masked: string | null }>>(`/admin/webhooks/${id}/calls`, q),
    // AI apps (MCP clients); changes are owner only
    aiApps: () => this.get<{ items: T.AdminAIApp[] }>('/admin/ai-apps'),
    addAIApp: (b: { name: string; redirect_uris: string[] }) => this.post<{ client: T.AdminAIApp }>('/admin/ai-apps', b),
    updateAIApp: (id: string, b: { allowed?: boolean; blocked?: boolean }) => this.patch<void>(`/admin/ai-apps/${id}`, b),
    deleteAIApp: (id: string) => this.del<void>(`/admin/ai-apps/${id}`),
    aiCalls: (q: { user_id?: string; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.MCPCallEntry>>('/admin/ai-apps/calls', q),
    audit: (q: { actor_id?: string; action?: string; target_type?: string; result?: string; from?: string; to?: string; cursor?: string | null; limit?: number } = {}) => this.get<T.Page<T.AuditEntry>>('/admin/audit', q),
    auditExportUrl: (q: { from: string; to: string; actor_id?: string; action?: string; result?: string }) => `${this.v1}/admin/audit/export${this.http.qs(q)}`,
    auditExport: async (q: { from: string; to: string; actor_id?: string; action?: string; result?: string }) => {
      const res = await this.http.request<Response>('GET', `${this.v1}/admin/audit/export`, { query: q, raw: true });
      return res.text();
    },
  };
}
