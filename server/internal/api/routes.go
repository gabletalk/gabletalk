package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"server/internal/httpx"
)

func urlParam(r *http.Request, k string) string { return chi.URLParam(r, k) }
func chiParam(r *http.Request, k string) string { return chi.URLParam(r, k) }
func itoa(i int) string                         { return strconv.Itoa(i) }

// likeEscape escapes LIKE/ILIKE wildcards in user input.
func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func (s *Server) registerJobs() {
	s.jobs.Register("email", func(_ context.Context, payload json.RawMessage) error {
		var m struct{ To, Subject, Body string }
		var raw struct {
			To      string `json:"to"`
			Subject string `json:"subject"`
			Body    string `json:"body"`
		}
		if err := json.Unmarshal(payload, &raw); err != nil {
			return nil
		}
		m.To, m.Subject, m.Body = raw.To, raw.Subject, raw.Body
		return s.mailer().Send(m.To, m.Subject, m.Body)
	})
	s.jobs.Register("thumbnail", s.thumbnailJob)
	s.jobs.Register("event_delivery", s.deliverEventJob)
}

// Handler builds the full HTTP handler.
func (s *Server) Handler() http.Handler {
	r := chi.NewRouter()
	r.Use(s.withBase)
	r.Use(corsPreflight)

	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { httpx.WriteJSON(w, 200, map[string]any{"status": "ok"}) })
	r.Get("/readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := s.pool.Ping(ctx); err != nil {
			httpx.WriteError(w, httpx.E(503, "UNAVAILABLE", "database unavailable"), requestID(r))
			return
		}
		if err := s.stores.Active().Store.Ping(ctx); err != nil {
			httpx.WriteError(w, httpx.E(503, "UNAVAILABLE", "storage unavailable"), requestID(r))
			return
		}
		httpx.WriteJSON(w, 200, map[string]any{"status": "ready"})
	})
	r.Get("/ws", s.hWS)
	s.mcpRoutes(r) // MCP service and its OAuth endpoints; 404 until the owner turns it on
	r.Post("/hooks/{token}", s.hHook)
	r.Get("/files/{id}/content", s.hFileContent)
	r.Get("/files/{id}/thumb", s.hFileThumb)

	r.Route("/api/v1", func(r chi.Router) {
		// public
		r.Get("/workspace/public", s.public(s.hPublicWorkspace))
		r.Post("/auth/login", s.public(s.hLogin))
		r.Post("/auth/login/totp", s.public(s.hLoginTOTP))
		r.Post("/auth/password/forgot", s.public(s.hForgot))
		r.Post("/auth/password/reset", s.public(s.hReset))
		r.Post("/auth/join-request", s.public(s.hJoinRequest))
		r.Get("/invites/{token}", s.public(s.hGetInvite))
		r.Post("/invites/{token}/accept", s.public(s.hAcceptInvite))

		// auth
		r.Post("/auth/logout", s.authed(s.hLogout))
		r.Get("/auth/sessions", s.authed(s.hListSessions))
		r.Delete("/auth/sessions/{id}", s.authed(s.hDeleteSession))
		r.Post("/auth/sessions/revoke-others", s.authed(s.hRevokeOthers))
		r.Post("/auth/password/change", s.authed(s.hChangePassword))
		r.Get("/auth/2fa", s.authed(s.hGet2FA))
		r.Post("/auth/2fa/setup", s.authed(s.hSetup2FA))
		r.Post("/auth/2fa/enable", s.authed(s.hEnable2FA))
		r.Post("/auth/2fa/disable", s.authed(s.hDisable2FA))
		r.Post("/auth/2fa/recovery-codes", s.authed(s.hRecoveryCodes))

		// users and workspace
		r.Get("/me", s.authed(s.hMe))
		r.Patch("/me", s.authed(s.hPatchMe))
		r.Get("/me/prefs", s.authed(s.hGetPrefs))
		r.Patch("/me/prefs", s.authed(s.hPatchPrefs))
		r.Put("/me/dnd", s.authed(s.hPutDND))
		r.Delete("/me/dnd", s.authed(s.hDeleteDND))
		r.Put("/me/presence", s.authed(s.hPutPresence))
		r.Put("/me/status", s.authed(s.hPutStatus))
		r.Delete("/me/status", s.authed(s.hDeleteStatus))
		r.Get("/me/threads", s.authed(s.hMyThreads))
		r.Get("/me/mentions", s.authed(s.hMyMentions))
		r.Get("/me/saved", s.authed(s.hListSaved))
		r.Get("/me/saved/ids", s.authed(s.hSavedIDs))
		r.Put("/me/saved/{message_id}", s.authed(s.hSave))
		r.Patch("/me/saved/{message_id}", s.authed(s.hPatchSaved))
		r.Delete("/me/saved/{message_id}", s.authed(s.hUnsave))
		r.Get("/me/drafts", s.authed(s.hListDrafts))
		r.Put("/me/drafts/{stream_id}", s.authed(s.hPutDraft))
		r.Delete("/me/drafts/{stream_id}", s.authed(s.hDeleteDraft))
		r.Get("/me/sidebar/sections", s.authed(s.hListSections))
		r.Post("/me/sidebar/sections", s.authed(s.hCreateSection))
		r.Put("/me/sidebar/sections/order", s.authed(s.hOrderSections))
		r.Patch("/me/sidebar/sections/{id}", s.authed(s.hPatchSection))
		r.Delete("/me/sidebar/sections/{id}", s.authed(s.hDeleteSection))
		r.Get("/users", s.authed(s.hListUsers))
		r.Get("/users/{id}", s.authed(s.hGetUser))
		r.Get("/workspace", s.authed(s.hWorkspace))
		r.Get("/presence", s.authed(s.hPresence))
		r.Get("/emoji", s.authed(s.hListEmoji))
		r.Get("/emoji/{name}/image", s.authed(s.hEmojiImage))
		r.Get("/commands", s.authed(s.hListCommands))

		// AI apps (MCP service): consent, my connected apps, personal tokens
		r.Get("/oauth/requests/{id}", s.authed(s.hGetOAuthRequest))
		r.Post("/oauth/requests/{id}/approve", s.authed(s.hApproveOAuthRequest))
		r.Post("/oauth/requests/{id}/deny", s.authed(s.hDenyOAuthRequest))
		r.Get("/me/ai-apps", s.authed(s.hMyAIApps))
		r.Delete("/me/ai-apps/{id}", s.authed(s.hRevokeMyAIApp))
		r.Get("/me/ai-apps/calls", s.authed(s.hMyAICalls))
		r.Post("/me/personal-tokens", s.authed(s.hCreatePersonalToken))
		r.Delete("/me/personal-tokens/{id}", s.authed(s.hRevokePersonalToken))

		// conversations
		r.Get("/conversations/browse", s.authed(s.hBrowse))
		r.Post("/conversations", s.authed(s.hCreateConversation))
		r.Get("/conversations/{id}", s.authed(s.hGetConversation))
		r.Patch("/conversations/{id}", s.authed(s.hPatchConversation))
		r.Post("/conversations/{id}/join", s.authed(s.hJoin))
		r.Post("/conversations/{id}/leave", s.authed(s.hLeave))
		r.Get("/conversations/{id}/members", s.authed(s.hListMembers))
		r.Post("/conversations/{id}/members", s.authed(s.hAddMembers))
		r.Delete("/conversations/{id}/members/{user_id}", s.authed(s.hRemoveMember))
		r.Patch("/conversations/{id}/members/{user_id}", s.authed(s.hSetMemberRole))
		r.Post("/conversations/{id}/archive", s.authed(s.hArchive))
		r.Post("/conversations/{id}/unarchive", s.authed(s.hUnarchive))
		r.Post("/conversations/{id}/convert", s.authed(s.hConvert))
		r.Patch("/conversations/{id}/membership", s.authed(s.hPatchMembership))
		r.Post("/conversations/{id}/read", s.authed(s.hRead))
		r.Post("/conversations/{id}/unread", s.authed(s.hUnread))
		r.Get("/conversations/{id}/files", s.authed(s.hConvFiles))
		r.Get("/conversations/{id}/pins", s.authed(s.hListPins))
		r.Post("/conversations/{id}/commands", s.authed(s.hRunCommand))
		r.Put("/conversations/{id}/pins/{message_id}", s.authed(s.hPin))
		r.Delete("/conversations/{id}/pins/{message_id}", s.authed(s.hUnpin))

		// messages
		r.Post("/conversations/{id}/messages", s.authed(s.hSendMessage))
		r.Get("/conversations/{id}/messages", s.authed(s.hConvMessages))
		r.Get("/conversations/{id}/events", s.authed(s.hConvEvents))
		r.Get("/messages/{id}", s.authed(s.hGetMessage))
		r.Patch("/messages/{id}", s.authed(s.hEditMessage))
		r.Delete("/messages/{id}", s.authed(s.hDeleteMessage))
		r.Post("/messages/{id}/forward", s.authed(s.hForwardMessage))

		// threads
		r.Post("/threads/{root_message_id}/messages", s.authed(s.hThreadReply))
		r.Get("/threads/{root_message_id}", s.authed(s.hGetThread))
		r.Get("/threads/{root_message_id}/messages", s.authed(s.hThreadMessages))
		r.Get("/threads/{root_message_id}/events", s.authed(s.hThreadEvents))
		r.Put("/threads/{root_message_id}/follow", s.authed(s.hThreadFollow))
		r.Post("/threads/{root_message_id}/read", s.authed(s.hThreadRead))

		// reactions
		r.Put("/messages/{id}/reactions/{emoji}", s.authed(s.hAddReaction))
		r.Delete("/messages/{id}/reactions/{emoji}", s.authed(s.hRemoveReaction))
		r.Get("/messages/{id}/reactions", s.authed(s.hListReactions))

		// files, sync, search
		r.Post("/files", s.authed(s.hUpload))
		r.Get("/files/{id}", s.authed(s.hGetFile))
		r.Get("/files/{id}/thumb", s.authed(s.hFileThumbStable))
		r.Get("/files/{id}/inline", s.authed(s.hFileInlineStable))
		r.Get("/sync/conversations", s.authed(s.hSyncConversations))
		r.Get("/sync/threads", s.authed(s.hSyncThreads))
		r.Get("/search/messages", s.authed(s.hSearchMessages))
		r.Get("/search/files", s.authed(s.hSearchFiles))
		r.Get("/search/quick", s.authed(s.hSearchQuick))

		// webhooks
		r.Post("/webhooks", s.authed(s.hCreateWebhook))
		r.Get("/webhooks", s.authed(s.hListMyWebhooks))
		r.Patch("/webhooks/{id}", s.authed(s.hPatchWebhook))
		r.Post("/webhooks/{id}/rotate", s.authed(s.hRotateWebhook))
		r.Post("/webhooks/{id}/revoke", s.authed(s.revokeWebhook))

		// admin
		r.Get("/admin/dashboard", s.admin(s.hDashboard))
		r.Get("/admin/dashboard/export", s.admin(s.hDashboardExport))
		r.Get("/admin/jobs", s.admin(s.hAdminJobs))
		r.Post("/admin/jobs/retry-all", s.admin(s.hRetryAllJobs))
		r.Post("/admin/jobs/{id}/retry", s.admin(s.hRetryJob))
		r.Get("/admin/members", s.admin(s.hAdminMembers))
		r.Post("/admin/members/invite", s.admin(s.hAdminInviteEmail))
		r.Post("/admin/invites", s.admin(s.hAdminCreateInvite))
		r.Get("/admin/invites", s.admin(s.hAdminListInvites))
		r.Delete("/admin/invites/{id}", s.admin(s.hAdminRevokeInvite))
		r.Patch("/admin/members/{id}", s.admin(s.hAdminSetRole))
		r.Post("/admin/members/{id}/deactivate", s.admin(s.hDeactivate))
		r.Post("/admin/members/{id}/reactivate", s.admin(s.hReactivate))
		r.Post("/admin/members/{id}/2fa/reset", s.admin(s.hAdminReset2FA))
		r.Post("/admin/members/{id}/sessions/revoke", s.admin(s.hAdminRevokeSessions))
		r.Post("/admin/members/{id}/password/reset", s.admin(s.hAdminResetEmail))
		r.Post("/admin/members/{id}/password/reset-link", s.admin(s.hAdminResetLink))
		r.Post("/admin/members/{id}/anonymize", s.admin(s.hAnonymize))
		r.Get("/admin/conversations", s.admin(s.hAdminConversations))
		r.Get("/admin/emoji", s.admin(s.hAdminListEmoji))
		r.Post("/admin/emoji", s.admin(s.hAdminCreateEmoji))
		r.Delete("/admin/emoji/{name}", s.admin(s.hAdminDeleteEmoji))
		r.Post("/admin/conversations/{id}/archive", s.admin(s.hAdminArchive))
		r.Post("/admin/conversations/{id}/unarchive", s.admin(s.hAdminUnarchive))
		r.Post("/admin/conversations/{id}/make-private", s.admin(s.hMakePrivate))
		r.Patch("/admin/conversations/{id}", s.admin(s.hAdminPatchConv))
		r.Get("/admin/settings", s.admin(s.hGetSettings))
		r.Patch("/admin/settings", s.admin(s.hPatchSettings))
		r.Get("/admin/security", s.owner(s.hGetSecurity))
		r.Patch("/admin/security", s.owner(s.hPatchSecurity))
		// third-party services: owner only
		r.Get("/admin/services/smtp", s.owner(s.hGetSMTP))
		r.Put("/admin/services/smtp", s.owner(s.hPutSMTP))
		r.Delete("/admin/services/smtp", s.owner(s.hDeleteSMTP))
		r.Post("/admin/services/smtp/test", s.owner(s.hTestSMTP))
		r.Get("/admin/storage/backends", s.owner(s.hListBackends))
		r.Post("/admin/storage/backends", s.owner(s.hCreateBackend))
		r.Post("/admin/storage/backends/test", s.owner(s.hTestBackend))
		r.Patch("/admin/storage/backends/{id}", s.owner(s.hPatchBackend))
		r.Post("/admin/storage/backends/{id}/activate", s.owner(s.hActivateBackend))
		r.Delete("/admin/storage/backends/{id}", s.owner(s.hDeleteBackend))
		r.Get("/admin/webhooks", s.admin(s.hAdminWebhooks))
		r.Post("/admin/webhooks/{id}/revoke", s.admin(s.revokeWebhook))
		r.Get("/admin/webhooks/{id}/calls", s.admin(s.hAdminWebhookCalls))
		r.Get("/admin/retention", s.owner(s.hGetRetention))
		r.Put("/admin/retention", s.owner(s.hPutRetention))
		r.Put("/admin/retention/conversations/{id}", s.owner(s.hPutConvRetention))
		r.Delete("/admin/retention/conversations/{id}", s.owner(s.hDeleteConvRetention))
		r.Get("/admin/bots", s.admin(s.hAdminListBots))
		r.Post("/admin/bots", s.admin(s.hAdminCreateBot))
		r.Patch("/admin/bots/{id}", s.admin(s.hAdminPatchBot))
		r.Delete("/admin/bots/{id}", s.admin(s.hAdminDeactivateBot))
		r.Post("/admin/bots/{id}/reactivate", s.admin(s.hAdminReactivateBot))
		r.Post("/admin/bots/{id}/tokens", s.admin(s.hAdminCreateBotToken))
		r.Delete("/admin/bots/{id}/tokens/{token_id}", s.admin(s.hAdminRevokeBotToken))
		r.Get("/admin/event-subscriptions", s.admin(s.hAdminListEventSubs))
		r.Post("/admin/event-subscriptions", s.admin(s.hAdminCreateEventSub))
		r.Patch("/admin/event-subscriptions/{id}", s.admin(s.hAdminPatchEventSub))
		r.Delete("/admin/event-subscriptions/{id}", s.admin(s.hAdminDeleteEventSub))
		r.Post("/admin/event-subscriptions/{id}/rotate-secret", s.admin(s.hAdminRotateEventSecret))
		r.Post("/admin/event-subscriptions/{id}/ping", s.admin(s.hAdminPingEventSub))
		r.Get("/admin/event-subscriptions/{id}/deliveries", s.admin(s.hAdminEventDeliveries))
		r.Get("/admin/slash-commands", s.admin(s.hAdminListCommands))
		r.Post("/admin/slash-commands", s.admin(s.hAdminCreateCommand))
		r.Patch("/admin/slash-commands/{id}", s.admin(s.hAdminPatchCommand))
		r.Delete("/admin/slash-commands/{id}", s.admin(s.hAdminDeleteCommand))
		r.Post("/admin/slash-commands/{id}/rotate-secret", s.admin(s.hAdminRotateCommandSecret))
		r.Get("/admin/ai-apps", s.admin(s.hAdminAIApps))
		r.Post("/admin/ai-apps", s.owner(s.hAdminRegisterAIApp))
		r.Patch("/admin/ai-apps/{id}", s.owner(s.hAdminPatchAIApp))
		r.Delete("/admin/ai-apps/{id}", s.owner(s.hAdminDeleteAIApp))
		r.Get("/admin/ai-apps/calls", s.admin(s.hAdminAICalls))
		r.Get("/admin/audit", s.admin(s.hAuditList))
		r.Get("/admin/audit/export", s.admin(s.hAuditExport))

		// optional modules; none in the community edition
		s.moduleRoutes(r)

		r.NotFound(func(w http.ResponseWriter, r *http.Request) { httpx.WriteError(w, httpx.ErrNotFound, requestID(r)) })
		r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
			httpx.WriteError(w, httpx.E(405, "METHOD_NOT_ALLOWED", "method not allowed"), requestID(r))
		})
	})

	r.NotFound(s.spa)
	return r
}

var reserved = []string{"/api/", "/ws", "/hooks/", "/files/", "/healthz", "/readyz", "/metrics", "/mcp", "/oauth/", "/.well-known/oauth-"}

// spa serves the embedded web client for every non-reserved GET.
func (s *Server) spa(w http.ResponseWriter, r *http.Request) {
	for _, p := range reserved {
		if strings.HasPrefix(r.URL.Path, p) {
			httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
			return
		}
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && s.WebUI != nil {
		s.WebUI.ServeHTTP(w, r)
		return
	}
	slog.Debug("no route", "path", "redacted")
	httpx.WriteError(w, httpx.ErrNotFound, requestID(r))
}
