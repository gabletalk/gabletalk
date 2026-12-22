// Types mirror packages/protocol/openapi.yaml. Unknown response fields are ignored by design.

/** guest: an outside account limited to the conversations it was added to. */
export type Role = 'member' | 'admin' | 'owner' | 'guest';
export type ConversationType = 'public_channel' | 'private_channel' | 'dm' | 'group_dm';
export type NotifyLevel = 'default' | 'all' | 'mentions' | 'none';

export interface User {
  id: string;
  display_name: string;
  title?: string | null;
  avatar_file_id?: string | null;
  timezone?: string | null;
  status?: 'active' | 'deactivated';
  kind?: 'human' | 'bot';
  role?: Role;
  email?: string;
  dnd_active?: boolean;
  /** null when none is set or it has expired (as of the response); see activeStatus() */
  custom_status?: CustomStatus | null;
  [k: string]: unknown;
}

/** Unsent composer text synced across devices. body "" in a draft.updated frame = removed. */
export interface Draft {
  /** conversation id, or the thread root message id */
  stream_id: string;
  conversation_id: string;
  /** set for a thread's composer */
  root_message_id: string | null;
  body: string;
  updated_at: string;
}

/** Custom status: an emoji and a short text next to a user's name. */
export interface CustomStatus {
  emoji: string;
  text: string;
  /** null = until cleared */
  expires_at: string | null;
}

/** The status if it is set and has not expired at `now`. */
export function activeStatus(cs: CustomStatus | null | undefined, now = Date.now()): CustomStatus | null {
  if (!cs || (!cs.emoji && !cs.text)) return null;
  if (cs.expires_at && Date.parse(cs.expires_at) <= now) return null;
  return cs;
}

export interface MeUser extends User {
  email: string;
  role: Role;
  must_change_password?: boolean;
  locale?: string | null;
}

export interface Conversation {
  id: string;
  type: ConversationType;
  name: string | null;
  topic: string | null;
  description: string | null;
  is_default?: boolean;
  archived_at: string | null;
  member_count: number;
  created_by?: string | null;
  created_at?: string;
  last_seq: number;
  event_version: number;
  change_seq: number;
  last_message_at?: string | null;
  /** Visible floor: messages with seq at or below it were removed by the retention policy; never shown again. */
  retention_through_seq?: number;
  participant_ids?: string[];
}

export interface Membership {
  role: 'member' | 'manager';
  joined_at: string;
  left_at: string | null;
  last_read_seq: number;
  notify_level: NotifyLevel;
  muted: boolean;
  starred: boolean;
  hidden: boolean;
  activated_at?: string | null;
  unread_count: number;
  mention_count: number;
  change_seq?: number;
  /** my sidebar section for this conversation; null = the built-in group */
  section_id?: string | null;
}

/** A user's own named group in the sidebar. */
/** A custom emoji; written `:name:` in message text and reactions. */
export interface CustomEmoji {
  name: string;
  /** same-origin image URL; changes when the image changes */
  url: string;
}

/** What a bot token may call. */
export type BotScope = 'conversations:read' | 'conversations:join' | 'messages:read' | 'messages:write' | 'files:read' | 'files:write' | 'users:read';
export const BOT_SCOPES: BotScope[] = ['conversations:read', 'conversations:join', 'messages:read', 'messages:write', 'files:read', 'files:write', 'users:read'];

export interface BotToken {
  id: string;
  name: string;
  scopes: BotScope[];
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
}

/** Admin view of a bot account; tokens never include their secrets. */
export interface Bot {
  user: User;
  description: string;
  created_by: string | null;
  created_at: string;
  tokens: BotToken[];
}

/** Outbound event types. */
export type EventType = 'message.created' | 'message.updated' | 'message.deleted' | 'reaction.added' | 'reaction.removed' | 'member.joined' | 'member.left' | 'mention';
export const EVENT_TYPES: EventType[] = ['message.created', 'message.updated', 'message.deleted', 'reaction.added', 'reaction.removed', 'member.joined', 'member.left', 'mention'];

export interface EventSubscription {
  id: string;
  bot_id: string;
  url: string;
  event_types: EventType[];
  enabled: boolean;
  created_by: string | null;
  created_at: string;
  updated_at: string;
  last_delivery: { state: 'pending' | 'delivered' | 'failed'; at: string; error: string | null } | null;
  failed_last_24h: number;
}

export interface EventDelivery {
  id: string;
  event_id: string;
  event_type: string;
  state: 'pending' | 'delivered' | 'failed';
  attempts: number;
  last_status_code: number | null;
  last_error: string | null;
  created_at: string;
  finished_at: string | null;
}

/** A command the composer offers after "/". Built-in ones carry no description: show localized text. */
export interface CommandInfo {
  name: string;
  builtin: boolean;
  description: string;
  usage_hint: string;
  bot_id: string | null;
}

/** Outcome of running a command. ephemeral answers are for the caller only and are not stored. */
export interface CommandResult {
  response_type: 'ephemeral' | 'in_channel';
  text: string | null;
  message: Message | null;
  builtin: { command: string; added?: string[]; topic?: string; muted?: boolean } | null;
  notice: 'BOT_NOT_IN_CONVERSATION' | 'BOT_CANNOT_POST' | null;
}

/** Admin view of a custom slash command; the signing secret is never listed. */
export interface SlashCommand {
  id: string;
  bot_id: string;
  name: string;
  description: string;
  usage_hint: string;
  url: string;
  enabled: boolean;
  created_by: string | null;
  created_at: string;
  updated_at: string;
}

export interface AdminCustomEmoji extends CustomEmoji {
  content_type: 'image/png' | 'image/gif';
  size_bytes: number;
  width: number;
  height: number;
  created_at: string;
  created_by: { id: string; display_name: string | null } | null;
}

export interface SidebarSection {
  id: string;
  name: string;
  position: number;
}

export interface FileRef {
  id: string;
  name: string;
  mime: string;
  size_bytes: number;
  width?: number | null;
  height?: number | null;
  has_thumb?: boolean;
}

export interface ThreadSummary {
  reply_count: number;
  last_reply_at: string | null;
  participant_ids: string[];
  following?: boolean;
}

export interface Reaction {
  emoji: string;
  count: number;
  me: boolean;
}

export interface Message {
  id: string;
  conversation_id: string;
  stream_id: string;
  seq: number;
  kind: 'text' | 'system';
  sender_id: string | null;
  sender_kind: 'user' | 'integration' | 'system';
  integration?: { id: string; display_name: string; avatar_file_id?: string | null } | null;
  body: string;
  meta?: Record<string, unknown> | null;
  files: FileRef[];
  mentions: { user_ids: string[]; channel: boolean; here: boolean };
  reactions: Reaction[];
  thread: ThreadSummary | null;
  broadcast_of?: string | null;
  pinned?: boolean;
  edited_at: string | null;
  deleted_at: string | null;
  created_at: string;
  client_msg_no?: string | null;
}

/** meta.forward of a forwarded message: a snapshot of the original when it was forwarded. */
export interface ForwardSnapshot {
  message_id: string;
  /** the original was deleted: only message_id is left */
  deleted: boolean;
  conversation_id?: string;
  conversation_type?: 'public_channel' | 'private_channel' | 'dm' | 'group_dm';
  /** public channels only */
  conversation_name?: string | null;
  stream_id?: string;
  seq?: number;
  sender_id?: string | null;
  sender_kind?: 'user' | 'integration' | 'system';
  /** integration display name */
  sender_name?: string | null;
  body?: string;
  created_at?: string;
}

export type MCPAccess = 'off' | 'read' | 'read_write';
export type MCPScope = 'mcp:read' | 'mcp:write';

export interface WorkspaceMCP {
  access: MCPAccess;
  /** public_only: AI apps never see direct messages or private channels */
  conversation_scope: 'all' | 'public_only';
  personal_tokens: boolean;
  /** when access last left off; members see the notice once after this */
  enabled_at: string | null;
  /** the address to give an AI app */
  url: string;
}

export interface AIClient {
  id: string;
  client_id: string;
  kind: 'metadata' | 'dynamic' | 'registered';
  /** as the app names itself (not verified) */
  name: string;
  /** host of the metadata document URL */
  host: string | null;
}

export interface OAuthRequestInfo {
  id: string;
  client: AIClient;
  redirect_host: string;
  /** the code goes to a program on this computer */
  localhost_only: boolean;
  scopes_requested: string[];
  scopes_granted: MCPScope[];
  conversation_scope: 'all' | 'public_only';
}

export interface AIAppGrant {
  id: string;
  client: AIClient;
  scopes: MCPScope[];
  created_at: string;
  last_used_at: string | null;
  blocked: boolean;
}

export interface PersonalToken {
  id: string;
  name: string;
  scopes: MCPScope[];
  created_at: string;
  expires_at: string;
  last_used_at: string | null;
}

export interface AdminAIApp extends AIClient {
  redirect_uris: string[];
  allowed: boolean;
  blocked_at: string | null;
  created_at: string;
  last_used_at: string | null;
  users: number;
}

export interface MCPCallEntry {
  at: string;
  app: string;
  personal_token: boolean;
  tool: string;
  result_count: number;
  error_code: string | null;
  /** only in my own list */
  conversation?: { id: string; type: string; name: string } | null;
  /** only in the admin list */
  user?: { id: string; display_name: string };
}

/** meta.via of a message an AI app sent for its author. */
export function sentViaOf(m: Pick<Message, 'meta'>): string | null {
  const v = (m.meta as { via?: { kind?: unknown; name?: unknown } } | null | undefined)?.via;
  return v && typeof v === 'object' && v.kind === 'ai_app' && typeof v.name === 'string' ? v.name : null;
}

/** The snapshot when `m` is a forward, else null. */
export function forwardOf(m: Pick<Message, 'meta'>): ForwardSnapshot | null {
  const f = (m.meta as { forward?: unknown } | null | undefined)?.forward;
  return f && typeof f === 'object' && typeof (f as ForwardSnapshot).message_id === 'string' ? (f as ForwardSnapshot) : null;
}

/** One entry of meta.link_previews: a text preview of a link in the body, added by the server after sending. */
export interface LinkPreview {
  url: string;
  title: string;
  description: string;
  site_name: string;
}

/** The link previews of `m` (plain text; only http(s) links), or an empty list. */
export function linkPreviewsOf(m: Pick<Message, 'meta'>): LinkPreview[] {
  const lp = (m.meta as { link_previews?: unknown } | null | undefined)?.link_previews;
  if (!Array.isArray(lp)) return [];
  return lp.filter((p): p is LinkPreview => !!p && typeof p === 'object' && typeof (p as LinkPreview).url === 'string' && /^https?:\/\//i.test((p as LinkPreview).url)
    && typeof (p as LinkPreview).title === 'string' && typeof (p as LinkPreview).description === 'string' && typeof (p as LinkPreview).site_name === 'string');
}

/** Whether `role` may create channels under the workspace policy (guests never). */
export function canCreateChannels(policy: 'everyone' | 'admins' | boolean | undefined, role: Role | undefined): boolean {
  if (role === 'guest') return false;
  if (policy === 'admins') return role === 'admin' || role === 'owner';
  return policy !== false;
}

export interface StreamInfo {
  last_seq: number;
  event_version: number;
  /** history and events only: the stream's visible floor (see Conversation) */
  retention_through_seq?: number;
}

export interface MessagePage {
  items: Message[];
  has_more?: boolean;
  has_more_before?: boolean;
  has_more_after?: boolean;
  stream: StreamInfo;
}

export interface EventsPage {
  items: Array<{ message_id: string; version: number; kinds: string[]; message: Message }>;
  next_version: number;
  done: boolean;
  stream: StreamInfo;
}

export interface Page<T> {
  items: T[];
  next_cursor: string | null;
  has_more: boolean;
}

export interface SyncPage<T> {
  items: T[];
  next_cursor: string | number | null;
  done: boolean;
}

export interface SyncConversationItem {
  conversation: Conversation;
  membership: Membership;
  last_message: Message | null;
  change_seq: number;
}

export interface ThreadMembership {
  following: boolean;
  participated: boolean;
  last_read_seq: number;
  unread_count: number;
}

export interface ThreadInfo {
  reply_count: number;
  last_reply_at: string | null;
  last_seq: number;
  event_version: number;
  /** visible floor of the thread's replies (see Conversation) */
  retention_through_seq?: number;
  participant_ids?: string[];
}

export interface ThreadListItem {
  root_message: Message;
  conversation_id: string;
  thread: ThreadInfo;
  membership: ThreadMembership;
  change_seq?: number;
}

export interface Workspace {
  name: string;
  logo_url: string | null;
  default_theme: string | null;
  default_density: 'comfortable' | 'compact' | null;
  policies: {
    group_dm_max_members: number;
    max_upload_bytes: number;
    edit_window_s: number | null;
    delete_window_s: number | null;
    mention_all_scope: 'everyone' | 'managers' | 'admins';
    mention_confirm_threshold: number;
    /** everyone / admins; guests never can (use canCreateChannels()) */
    can_create_channels: 'everyone' | 'admins' | boolean;
    /** members may forward messages; absent from older servers = allowed */
    allow_forwarding?: boolean;
    /** workspace message retention in force, in days; null = forever (channels may differ) */
    retention_days?: number | null;
  };
  compliance_notice: unknown | null;
  /** http(s) address of the organization's own privacy notice; absent from older servers */
  privacy_notice_url?: string | null;
  /** Optional modules compiled into the server, by name; show a module's features only when it is listed. */
  modules: string[];
  /** MCP service for AI apps; absent from older servers = off. */
  mcp?: WorkspaceMCP;
  /** Fields added by optional modules (each module documents its own). */
  [moduleField: string]: unknown;
}

export interface UiPrefs {
  theme?: string | null;
  mode?: 'light' | 'dark' | 'system';
  density?: 'comfortable' | 'compact';
  sidebar?: Record<string, unknown>;
  [k: string]: unknown;
}

export interface Prefs {
  ui: UiPrefs;
  default_notify: 'all' | 'mentions' | 'none';
  dnd_schedule: { enabled: boolean; days: number[]; start: string; end: string } | null;
  dnd_until?: string | null;
  dnd_active?: boolean;
  /** keyword alerts: new messages containing one of these notify like a mention */
  keywords?: string[];
  [k: string]: unknown;
}

export interface LoginResult {
  status?: 'totp_required';
  challenge?: string;
  user?: MeUser;
  must_change_password?: boolean;
  csrf_token?: string;
  token?: string;
}

export interface MeResponse {
  user: MeUser;
  prefs: Prefs;
  two_factor_required: boolean;
  workspace: Workspace;
}

export interface SessionInfo {
  id: string;
  client: string;
  device_label: string | null;
  created_at: string;
  last_seen_at: string;
  current: boolean;
}

export interface FileInfo {
  id: string;
  name: string;
  mime: string;
  size_bytes: number;
  width?: number | null;
  height?: number | null;
  download_url: string;
  thumb_url?: string | null;
  url_expires_at: string;
}

export interface UploadedFile {
  id: string;
  name: string;
  mime: string;
  size_bytes: number;
  purpose: string;
  status: 'pending';
}

export interface SearchHit {
  message: Message;
  conversation: { id: string; type: ConversationType; name: string | null };
  root_message_id?: string | null;
}

/** One of my saved messages (GET /me/saved). Deleted or no-longer-readable messages stay as placeholders. */
export interface SavedItem {
  message_id: string;
  saved_at: string;
  done_at: string | null;
  /** when to remind; null when there is no reminder */
  remind_at: string | null;
  /** when the reminder went off; set = due until done, removed or moved */
  reminded_at: string | null;
  message: Message | null;
  conversation: { id: string; type: ConversationType; name: string | null } | null;
  root_message_id: string | null;
  unavailable: 'deleted' | 'no_access' | null;
}

/** A reminder on one of my saved messages, as the client keeps it. */
export interface SavedReminder { remind_at: string; reminded_at: string | null }

export interface WebhookRec {
  id: string;
  conversation_id: string;
  name: string;
  display_name: string;
  created_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
  created_by?: string;
}

export interface AdminMember extends User {
  email: string;
  role: Role;
  status: 'active' | 'deactivated';
  created_at: string;
  two_factor_enabled?: boolean;
  last_active_at?: string | null;
}

export interface AdminInvite {
  id: string;
  email: string | null;
  role: Role;
  created_by: string;
  expires_at: string;
  max_uses: number | null;
  use_count: number;
  revoked_at: string | null;
}

export interface AuditEntry {
  id: string;
  at: string;
  actor_id: string | null;
  actor_kind: string;
  action: string;
  target_type: string | null;
  target_id: string | null;
  result: string;
  ip_masked: string | null;
  details: Record<string, unknown> | null;
}

export interface AdminSettings {
  name: string;
  logo_file_id: string | null;
  allowed_email_domains: string[];
  join_by_domain: boolean;
  invite_policy: 'admins' | 'members';
  channel_invite_scope: 'members' | 'managers';
  can_create_channels: 'everyone' | 'admins';
  mention_all_scope: 'everyone' | 'managers' | 'admins';
  mention_confirm_threshold: number;
  edit_window_s: number | null;
  delete_window_s: number | null;
  max_upload_bytes: number;
  group_dm_max_members: number;
  default_theme: string | null;
  default_density: 'comfortable' | 'compact' | null;
  webhook_creators: 'admins' | 'members';
  allow_forwarding: boolean;
  /** the server fetches previews of links in new messages; absent from older servers */
  link_previews?: boolean;
  /** owner only: guest accounts are allowed; absent from older servers = off */
  guest_accounts?: boolean;
  /** owner only: http(s) address of the organization's privacy notice; absent from older servers */
  privacy_notice_url?: string | null;
  /** owner only: MCP service for AI apps; absent from older servers */
  mcp_access?: MCPAccess;
  mcp_conversation_scope?: 'all' | 'public_only';
  mcp_client_registration?: 'open' | 'allowlist';
  mcp_personal_tokens?: boolean;
  /** read only */
  mcp_enabled_at?: string | null;
}

export interface AdminSecurity {
  require_2fa: 'off' | 'admins' | 'all';
  session_ttl_s: number;
  password_policy: { min_length: number; require_mixed_case: boolean; require_digit: boolean; require_symbol: boolean };
}

// ---- third-party services (owner only) ------------------------------------

/** A stored secret is never returned: only whether it is set and, for long values, its last 4 characters. */
export interface ServiceSecret { set: boolean; hint: string | null }

export interface SMTPConfig { host: string; port: number; username: string; from: string; tls: 'starttls' | 'tls' | 'none' }

/** password omitted = keep the stored one. */
export interface SMTPInput extends SMTPConfig { password?: string }

export interface SMTPSettings {
  source: 'env' | 'admin' | 'none';
  editable: boolean;
  config: SMTPConfig | null;
  secrets: { password: ServiceSecret };
  updated_at: string | null;
  updated_by: string | null;
  error: string | null;
}

export interface S3BackendConfig {
  endpoint: string; region: string; bucket: string; prefix: string; access_key_id: string;
  force_path_style: boolean; download_mode: 'redirect' | 'proxy';
}

/** secret_access_key omitted = keep the stored one (required when creating). */
export interface StorageBackendInput extends Partial<S3BackendConfig> { name: string; secret_access_key?: string }

export interface StorageBackend {
  id: string;
  name: string;
  driver: 'local' | 's3';
  source: 'builtin' | 'admin' | 'env';
  active: boolean;
  config: S3BackendConfig | null;
  secrets: { secret_access_key: ServiceSecret } | null;
  files: { count: number; bytes: number };
  created_at: string;
  updated_at: string;
  error: string | null;
}

// ---- WebSocket ----------------------------------------------------------

export interface ServerFrame {
  type: string;
  id?: string;
  data: any;
}

export interface ClientFrame {
  type: 'ping' | 'subscribe' | 'unsubscribe' | 'typing';
  id: string;
  data: Record<string, unknown>;
}

export interface NotifyData {
  reason: 'mention' | 'dm' | 'group_dm' | 'all' | 'reminder' | 'keyword';
  conversation_id: string;
  stream_id: string;
  message_id: string;
  seq: number;
  sender_id: string;
  preview: string;
}

/** How long a conversation keeps messages (GET /conversations/{id}). */
export interface ConversationRetention {
  /** null = forever */
  keep_days: number | null;
  source: 'workspace' | 'conversation';
  /** a shorter value that applies at effective_at */
  upcoming: { keep_days: number; effective_at: string } | null;
}

/** One retention policy as the owner sees it (GET /admin/retention). */
export interface RetentionPolicy {
  /** null = forever */
  keep_days: number | null;
  /** channel policies only: follows the workspace policy */
  inherit?: boolean;
  effective_at: string | null;
  /** a change that keeps less waits until effective_at; `previous` applies until then */
  pending: boolean;
  previous: { keep_days: number | null; inherit?: boolean } | null;
  updated_by: string | null;
  updated_at: string | null;
}

export interface RetentionSettings {
  workspace: RetentionPolicy;
  conversations: Array<{ conversation: { id: string; type: ConversationType; name: string | null }; policy: RetentionPolicy }>;
  grace_s: number;
  max_days: number;
}
