package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"server/internal/audit"
	"server/internal/auth"
)

// Demo data: fictional members, channels, messages, threads, reactions, pins and files, for
// evaluation and screenshots. Everything goes through the real HTTP handlers, in process, so sequence
// numbers, mentions, thread summaries, unread counts and thumbnails are what real use produces.
//
//   - Members are fictional, use the reserved domain demo.invalid (RFC 2606) and have NO password
//     identity: nobody can sign in as them. Avatars are initials; no photos.
//   - Every action is done by a demo member, so it also works on a fresh install whose owner has not
//     changed the one-time password yet. Workspace owners are added to the channels and get DMs.
//   - Running it again changes nothing: members are found by email, channels by name, and every message
//     has a fixed client_msg_no, which the server de-duplicates.

const demoDomain = "demo.invalid"

type demoMember struct{ key, name, title, tz, locale string }

var demoMembers = []demoMember{
	{"maya", "Maya Ortiz", "Product lead", "America/New_York", "en"},
	{"daniel", "Daniel Kim", "Backend engineer", "Asia/Seoul", "en"},
	{"xiaoyu", "林小雨", "Product designer", "Asia/Shanghai", "zh-Hans"},
	{"priya", "Priya Raman", "QA engineer", "Asia/Kolkata", "en"},
	{"tom", "Tom Becker", "IT operations", "Europe/Berlin", "en"},
	{"siyuan", "陈思远", "Customer success", "Asia/Shanghai", "zh-Hans"},
	{"sofia", "Sofia Rossi", "Marketing", "Europe/Rome", "en"},
	{"omar", "Omar Haddad", "Frontend engineer", "Europe/London", "en"},
}

// A demo message. {@key} becomes a mention of that member ({@owner} = the first owner), {@channel} an @channel.
type demoMsg struct {
	by      string
	body    string
	file    string // "chart" (PNG) or "csv"
	react   map[string][]string
	pin     bool
	edit    string // edited afterwards to this text
	del     bool   // deleted afterwards
	replies []demoMsg
}

type demoConv struct {
	key, kind, name, topic, by string
	members                    []string // member keys; owners are always added
	msgs                       []demoMsg
}

var demoConvs = []demoConv{
	{key: "general", kind: "general", by: "maya", members: []string{"maya", "daniel", "xiaoyu", "priya", "tom", "siyuan", "sofia", "omar"}, msgs: []demoMsg{
		{by: "maya", body: "Good morning everyone! The **2.0 planning doc** is ready for comments; please add yours by Thursday.", react: map[string][]string{"👍": {"daniel", "priya", "omar"}, "🎉": {"sofia"}}, pin: true},
		{by: "tom", body: "Reminder: the office Wi-Fi password changes on Monday. The new one is in the IT wiki, not in chat."},
		{by: "sofia", body: "Customer webinar went well, 120 sign-ups. Recording will be shared next week.", react: map[string][]string{"🙌": {"maya", "siyuan"}}},
		{by: "xiaoyu", body: "新版图标已经放到设计频道了，欢迎大家提意见 🙂"},
		{by: "daniel", body: "Lunch & learn on Friday: *How our search index works*. Bring questions!", replies: []demoMsg{
			{by: "priya", body: "Will it be recorded?"},
			{by: "daniel", body: "Yes, I'll post the link here afterwards."},
		}},
	}},
	{key: "engineering", kind: "public_channel", name: "engineering", topic: "Builds, reviews and incidents", by: "daniel", members: []string{"daniel", "priya", "omar", "tom", "maya"}, msgs: []demoMsg{
		{by: "daniel", body: "Merged the pagination fix. Before:\n```go\nrows, err := q.Query(ctx, sql, limit)\n```\nAfter, we ask for one extra row to know if there is a next page:\n```go\nrows, err := q.Query(ctx, sql, limit+1)\n```", react: map[string][]string{"👀": {"omar"}}},
		{by: "priya", body: "Regression suite is green on staging ✅ Two flaky tests quarantined, tickets filed.", react: map[string][]string{"✅": {"daniel", "omar"}}},
		{by: "omar", body: "{@daniel} the message list now keeps its scroll position when older pages load. Can you review?", replies: []demoMsg{
			{by: "daniel", body: "Looking now. Nice that it doesn't need a library."},
			{by: "daniel", body: "Approved with one comment about the anchor restore after image loads."},
			{by: "omar", body: "Fixed, thanks!"},
		}},
		{by: "tom", body: "Planned maintenance: database backup restore drill on **Saturday 09:00–10:00 UTC**. No downtime expected.", pin: true},
		{by: "priya", body: "Weekly bug trend attached.", file: "chart"},
		{by: "omar", body: "Typo in the release notes, fixed", edit: "Typo in the release notes, fixed (thanks Priya)"},
		{by: "daniel", body: "ignore this, wrong channel", del: true},
		{by: "priya", body: "{@omar} can you check the Safari layout on the settings page when you have a minute?"},
	}},
	{key: "design", kind: "public_channel", name: "design", topic: "Design reviews and assets", by: "xiaoyu", members: []string{"xiaoyu", "maya", "omar", "sofia"}, msgs: []demoMsg{
		{by: "xiaoyu", body: "Sharing the new empty-state illustrations. Feedback welcome until Wednesday.", react: map[string][]string{"😍": {"sofia", "maya"}}},
		{by: "maya", body: "Love the direction. Could we test the darker sidebar with the compact density too?", replies: []demoMsg{
			{by: "xiaoyu", body: "好的，我明天出一版紧凑模式的对比图。"},
			{by: "omar", body: "I can wire it up behind a setting so we can try it in the app."},
		}},
		{by: "sofia", body: "For the launch page we need a 1200×630 version of the hero image."},
	}},
	{key: "support", kind: "public_channel", name: "客户支持", topic: "客户问题跟进（中文频道示例）", by: "siyuan", members: []string{"siyuan", "xiaoyu", "maya", "priya"}, msgs: []demoMsg{
		{by: "siyuan", body: "本周共收到 37 个工单，其中 5 个与登录有关，已全部处理完毕。", file: "csv", react: map[string][]string{"👍": {"maya"}}},
		{by: "siyuan", body: "{@priya} 有客户反馈导出 CSV 时中文乱码，能帮忙复现一下吗？", replies: []demoMsg{
			{by: "priya", body: "Reproduced in Excel on Windows. It needs a UTF-8 BOM, I'll file it."},
			{by: "siyuan", body: "谢谢！我先告诉客户用「数据 → 自文本」导入。"},
		}},
		{by: "xiaoyu", body: "搜索功能可以直接搜中文，比如搜「工单」就能找到上面那条。"},
	}},
	{key: "random", kind: "public_channel", name: "random", topic: "Anything goes", by: "sofia", members: []string{"sofia", "tom", "omar", "daniel", "xiaoyu"}, msgs: []demoMsg{
		{by: "sofia", body: "Who's in for the board game night next Thursday? 🎲", react: map[string][]string{"🙋": {"tom", "omar", "xiaoyu"}}},
		{by: "tom", body: "The coffee machine on floor 3 is fixed ☕", react: map[string][]string{"🎉": {"daniel", "sofia", "omar"}}},
	}},
	{key: "leadership", kind: "private_channel", name: "leadership", topic: "Private: planning and hiring", by: "maya", members: []string{"maya", "tom"}, msgs: []demoMsg{
		{by: "maya", body: "Welcome {@owner}! This is a private channel: only its members can see it, administrators included."},
		{by: "tom", body: "Budget draft for next quarter is in the shared drive. Hardware refresh is the biggest item."},
	}},
	{key: "dm-maya", kind: "dm", by: "maya", msgs: []demoMsg{
		{by: "maya", body: "Hi! I set up some demo channels so you can look around. Direct messages like this one are private between the two of us."},
		{by: "maya", body: "Try searching for *backup* or 工单, and open the thread under Daniel's lunch & learn post."},
	}},
	{key: "dm-xiaoyu", kind: "dm", by: "xiaoyu", msgs: []demoMsg{
		{by: "xiaoyu", body: "你好！界面支持中文和英文，在设置里可以切换语言和主题。"},
	}},
	{key: "group", kind: "group_dm", by: "omar", members: []string{"omar", "daniel"}, msgs: []demoMsg{
		{by: "omar", body: "Quick sync about the desktop app release? I can do 15:00 my time."},
		{by: "daniel", body: "Works for me 👍"},
	}},
}

// DemoReport says what SeedDemo did.
type DemoReport struct {
	Members, Conversations, Messages int
}

type demoActor struct {
	s    *Server
	id   uuid.UUID
	tok  string
	csrf string
}

func (a *demoActor) do(ctx context.Context, method, path string, body any, ctype string) (int, map[string]any, error) {
	var rd *bytes.Reader
	switch b := body.(type) {
	case nil:
		rd = bytes.NewReader(nil)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, err := json.Marshal(b)
		if err != nil {
			return 0, nil, err
		}
		rd = bytes.NewReader(j)
		ctype = "application/json"
	}
	req := httptest.NewRequestWithContext(ctx, method, "/api/v1"+path, rd)
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.AddCookie(&http.Cookie{Name: a.s.sessionCookieName(), Value: a.tok})
	req.AddCookie(&http.Cookie{Name: "csrf_token", Value: a.csrf})
	req.Header.Set("X-CSRF-Token", a.csrf)
	rec := httptest.NewRecorder()
	a.s.Handler().ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code >= 300 {
		return rec.Code, out, fmt.Errorf("%s %s: %d %s", method, path, rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	return rec.Code, out, nil
}

func jsonStr(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

// SeedDemo creates the demo data. The workspace must have an owner (app admin create-owner).
func (s *Server) SeedDemo(ctx context.Context) (DemoReport, error) {
	var rep DemoReport
	start := time.Now()

	var owners []uuid.UUID
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE role='owner' AND status='active' ORDER BY created_at`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return rep, err
		}
		owners = append(owners, id)
	}
	rows.Close()
	if len(owners) == 0 {
		return rep, fmt.Errorf("no owner yet: run `app admin create-owner --email ...` first")
	}

	// members: no password identity, so nobody can sign in as them
	ids := map[string]uuid.UUID{"owner": owners[0]}
	for _, m := range demoMembers {
		email := m.key + ".demo@" + demoDomain
		var id uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE email=$1`, email).Scan(&id)
		if err == pgx.ErrNoRows {
			id = newID()
			err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO users (id, email, display_name, title, timezone, locale, role, status, must_change_password)
					VALUES ($1,$2,$3,$4,$5,$6,'member','active',false)`, id, email, m.name, m.title, m.tz, m.locale); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO user_prefs (user_id) VALUES ($1) ON CONFLICT DO NOTHING`, id)
				return err
			})
			rep.Members++
		}
		if err != nil {
			return rep, fmt.Errorf("member %s: %w", m.key, err)
		}
		ids[m.key] = id
	}

	// short-lived sessions for the demo members, removed when done
	actors := map[string]*demoActor{}
	var tokens []string
	defer func() {
		for _, t := range tokens {
			_, _ = s.pool.Exec(context.Background(), `DELETE FROM sessions WHERE token_hash=$1`, auth.HashToken(t))
		}
	}()
	actor := func(key string) (*demoActor, error) {
		if a := actors[key]; a != nil {
			return a, nil
		}
		tok, _, err := s.createSession(ctx, ids[key], "web", "demo data")
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
		a := &demoActor{s: s, id: ids[key], tok: tok, csrf: s.csrfFor(tok)}
		actors[key] = a
		return a, nil
	}
	mentionOf := func(key string) string {
		if key == "channel" {
			return "[@channel](mention:channel)"
		}
		var name string
		_ = s.pool.QueryRow(ctx, `SELECT display_name FROM users WHERE id=$1`, ids[key]).Scan(&name)
		return fmt.Sprintf("[@%s](mention:user:%s)", name, ids[key])
	}
	expand := func(body string) string {
		for k := range ids {
			body = strings.ReplaceAll(body, "{@"+k+"}", mentionOf(k))
		}
		return strings.ReplaceAll(body, "{@channel}", mentionOf("channel"))
	}

	var convIDs []uuid.UUID
	for _, c := range demoConvs {
		creator, err := actor(c.by)
		if err != nil {
			return rep, err
		}
		convID, err := s.demoConversation(ctx, creator, c, ids, owners, actor)
		if err != nil {
			return rep, fmt.Errorf("conversation %s: %w", c.key, err)
		}
		convIDs = append(convIDs, convID)
		rep.Conversations++
		for i, m := range c.msgs {
			n, err := s.demoSend(ctx, convID, nil, fmt.Sprintf("demo-%s-%d", c.key, i), m, actor, expand)
			if err != nil {
				return rep, fmt.Errorf("conversation %s message %d: %w", c.key, i, err)
			}
			rep.Messages += n
		}
	}

	// spread what this run created over the last six days, in the order it was sent
	if err := s.demoBackdate(ctx, convIDs, start); err != nil {
		return rep, err
	}
	audit.New(s.pool).Log(ctx, audit.Entry{ActorKind: "cli", Action: "demo.seed", TargetType: "workspace",
		Details: map[string]any{"members": rep.Members, "conversations": rep.Conversations, "messages": rep.Messages}})
	return rep, nil
}

func (s *Server) demoConversation(ctx context.Context, creator *demoActor, c demoConv, ids map[string]uuid.UUID, owners []uuid.UUID, actor func(string) (*demoActor, error)) (uuid.UUID, error) {
	var convID uuid.UUID
	switch c.kind {
	case "general":
		if err := s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE is_default AND type='public_channel' ORDER BY created_at LIMIT 1`).Scan(&convID); err != nil {
			return convID, fmt.Errorf("default channel: %w", err)
		}
	case "public_channel", "private_channel":
		err := s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE type=$1 AND name=$2 AND archived_at IS NULL`, c.kind, c.name).Scan(&convID)
		if err == pgx.ErrNoRows {
			_, out, err := creator.do(ctx, "POST", "/conversations", map[string]any{"type": c.kind, "name": c.name, "topic": c.topic}, "")
			if err != nil {
				return convID, err
			}
			convID = uuid.MustParse(jsonStr(out, "conversation", "id"))
		} else if err != nil {
			return convID, err
		}
	case "dm":
		_, out, err := creator.do(ctx, "POST", "/conversations", map[string]any{"type": "dm", "user_id": ids["owner"].String()}, "")
		if err != nil {
			return convID, err
		}
		return uuid.MustParse(jsonStr(out, "conversation", "id")), nil
	case "group_dm":
		users := []string{}
		for _, o := range owners[:1] {
			users = append(users, o.String())
		}
		for _, k := range c.members {
			if k != c.by {
				users = append(users, ids[k].String())
			}
		}
		// a group DM with the same people is reused by the server
		_, out, err := creator.do(ctx, "POST", "/conversations", map[string]any{"type": "group_dm", "user_ids": users}, "")
		if err != nil {
			return convID, err
		}
		return uuid.MustParse(jsonStr(out, "conversation", "id")), nil
	}
	// members: public channels are joined by each member; everyone else (owners, private) is added by the creator
	var add []string
	for _, k := range c.members {
		if k == c.by && c.kind != "general" {
			continue
		}
		if c.kind == "private_channel" {
			add = append(add, ids[k].String())
			continue
		}
		a, err := actor(k)
		if err != nil {
			return convID, err
		}
		if _, _, err := a.do(ctx, "POST", "/conversations/"+convID.String()+"/join", map[string]any{}, ""); err != nil && !strings.Contains(err.Error(), "ALREADY") {
			// joining twice is fine; anything else is not
			if !s.isMember(ctx, convID, a.id) {
				return convID, err
			}
		}
	}
	// owners are already in the default channel (create-owner puts them there); elsewhere the creator adds them
	if c.kind != "general" {
		for _, o := range owners {
			if !s.isMember(ctx, convID, o) {
				add = append(add, o.String())
			}
		}
	}
	var missing []string
	for _, u := range add {
		if !s.isMember(ctx, convID, uuid.MustParse(u)) {
			missing = append(missing, u)
		}
	}
	if len(missing) > 0 {
		if _, _, err := creator.do(ctx, "POST", "/conversations/"+convID.String()+"/members", map[string]any{"user_ids": missing}, ""); err != nil {
			return convID, err
		}
	}
	return convID, nil
}

func (s *Server) isMember(ctx context.Context, conv, user uuid.UUID) bool {
	var ok bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conversation_members WHERE conversation_id=$1 AND user_id=$2 AND left_at IS NULL)`, conv, user).Scan(&ok)
	return ok
}

// demoSend sends one message (and its replies, reactions, pin, edit, delete). Returns how many new messages it created.
func (s *Server) demoSend(ctx context.Context, conv uuid.UUID, root *uuid.UUID, no string, m demoMsg, actor func(string) (*demoActor, error), expand func(string) string) (int, error) {
	a, err := actor(m.by)
	if err != nil {
		return 0, err
	}
	// a message that already exists (earlier run) is returned as is; files are only uploaded for new ones
	// (looked up here, not replayed by the server: a group DM may be a new one on a later
	// run, and the server refuses a client_msg_no that was used in another conversation)
	var existing *uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id FROM messages WHERE sender_id=$1 AND client_msg_no=$2`, a.id, no).Scan(&existing); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return 0, err
	}
	exists := existing != nil
	in := map[string]any{"client_msg_no": no, "body": expand(m.body)}
	if m.file != "" && !exists {
		fid, err := s.demoUpload(ctx, a, m.file)
		if err != nil {
			return 0, err
		}
		in["file_ids"] = []string{fid}
	}
	path := "/conversations/" + conv.String() + "/messages"
	if root != nil {
		path = "/threads/" + root.String() + "/messages"
	}
	var msgID uuid.UUID
	if exists {
		msgID = *existing
	} else {
		_, out, err := a.do(ctx, "POST", path, in, "")
		if err != nil {
			return 0, err
		}
		msgID = uuid.MustParse(jsonStr(out, "message", "id"))
	}
	created := 0
	if !exists {
		created = 1
	}
	for emoji, who := range m.react {
		for _, k := range who {
			r, err := actor(k)
			if err != nil {
				return created, err
			}
			if _, _, err := r.do(ctx, "PUT", "/messages/"+msgID.String()+"/reactions/"+url.PathEscape(emoji), nil, ""); err != nil {
				return created, err
			}
		}
	}
	if m.pin {
		if _, _, err := a.do(ctx, "PUT", "/conversations/"+conv.String()+"/pins/"+msgID.String(), nil, ""); err != nil {
			return created, err
		}
	}
	for i, r := range m.replies {
		n, err := s.demoSend(ctx, conv, &msgID, fmt.Sprintf("%s-r%d", no, i), r, actor, expand)
		if err != nil {
			return created, err
		}
		created += n
	}
	if !exists && m.edit != "" {
		if _, _, err := a.do(ctx, "PATCH", "/messages/"+msgID.String(), map[string]any{"body": expand(m.edit)}, ""); err != nil {
			return created, err
		}
	}
	if !exists && m.del {
		if _, _, err := a.do(ctx, "DELETE", "/messages/"+msgID.String(), nil, ""); err != nil {
			return created, err
		}
	}
	return created, nil
}

func (s *Server) demoUpload(ctx context.Context, a *demoActor, kind string) (string, error) {
	var name string
	var data []byte
	switch kind {
	case "chart":
		name, data = "bug-trend.png", demoChart()
	default:
		name = "tickets-this-week.csv"
		data = []byte("category,count\nlogin,5\nbilling,9\nexport,6\nother,17\n")
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", name)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(data); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	_, out, err := a.do(ctx, "POST", "/files", buf.Bytes(), w.FormDataContentType())
	if err != nil {
		return "", err
	}
	if id := jsonStr(out, "id"); id != "" {
		return id, nil
	}
	return jsonStr(out, "file", "id"), nil
}

// demoChart draws a small bar chart (no text, no photos).
func demoChart() []byte {
	const w, h = 480, 260
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	bg := color.RGBA{0xF7, 0xF8, 0xFA, 0xFF}
	axis := color.RGBA{0xC9, 0xCE, 0xD6, 0xFF}
	bar := color.RGBA{0x2F, 0x6F, 0xD6, 0xFF}
	last := color.RGBA{0xE0, 0x7A, 0x1F, 0xFF}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, bg)
		}
	}
	for x := 30; x < w-20; x++ {
		img.Set(x, h-30, axis)
	}
	vals := []int{42, 38, 51, 47, 33, 29, 24, 19}
	bw := (w - 60) / len(vals)
	for i, v := range vals {
		c := bar
		if i == len(vals)-1 {
			c = last
		}
		top := h - 30 - v*4
		for x := 40 + i*bw; x < 40+i*bw+bw-12; x++ {
			for y := top; y < h-30; y++ {
				img.Set(x, y, c)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

// demoBackdate spreads the messages created by this run over the last six days, keeping their order, so
// the demo shows day dividers and realistic times. Only rows created since `since` in demo conversations move.
func (s *Server) demoBackdate(ctx context.Context, convs []uuid.UUID, since time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			WITH m AS (
				SELECT id, row_number() OVER (ORDER BY created_at, seq) AS rn, count(*) OVER () AS n
				FROM messages WHERE conversation_id = ANY($1) AND created_at >= $2
			)
			UPDATE messages x SET created_at = now() - interval '6 days' + (interval '6 days' - interval '20 minutes') * (m.rn::float / m.n),
				edited_at = CASE WHEN x.edited_at IS NULL THEN NULL ELSE now() - interval '6 days' + (interval '6 days' - interval '20 minutes') * (m.rn::float / m.n) + interval '2 minutes' END,
				deleted_at = CASE WHEN x.deleted_at IS NULL THEN NULL ELSE now() - interval '6 days' + (interval '6 days' - interval '20 minutes') * (m.rn::float / m.n) + interval '1 minute' END
			FROM m WHERE x.id = m.id`, convs, since); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE conversations c SET last_message_at = (SELECT max(created_at) FROM messages WHERE stream_id = c.id)
			WHERE c.id = ANY($1)`, convs); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE threads t SET last_reply_at = (SELECT max(created_at) FROM messages WHERE stream_id = t.root_message_id)
			WHERE t.conversation_id = ANY($1) AND t.last_reply_at >= $2`, convs, since)
		return err
	})
}
