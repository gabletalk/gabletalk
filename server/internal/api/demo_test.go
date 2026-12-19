package api

import (
	"context"
	"testing"
	"time"
)

func TestSeedDemo(t *testing.T) {
	needDB(t)
	ctx := context.Background()
	mkUser(t, "owner")
	var hasDefault bool
	if err := testPool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM conversations WHERE is_default AND type='public_channel')`).Scan(&hasDefault); err != nil {
		t.Fatal(err)
	}
	if !hasDefault {
		if _, err := testPool.Exec(ctx, `INSERT INTO conversations (id, type, name, is_default) VALUES ($1,'public_channel',$2,true)`, newID(), uniq("general")); err != nil {
			t.Fatal(err)
		}
	}

	rep, err := testSrv.SeedDemo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Conversations != len(demoConvs) || rep.Messages < 35 {
		t.Fatalf("first run: %+v", rep)
	}
	count := func(q string, args ...any) (n int) {
		t.Helper()
		if err := testPool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	demo := `(SELECT id FROM users WHERE email LIKE '%@` + demoDomain + `')`
	if n := count(`SELECT count(*) FROM users WHERE email LIKE '%@` + demoDomain + `'`); n != len(demoMembers) {
		t.Fatalf("members = %d", n)
	}
	// nobody can sign in as a demo member, and the seeding sessions are gone
	if n := count(`SELECT count(*) FROM identities WHERE user_id IN ` + demo); n != 0 {
		t.Fatalf("demo members have %d sign-in identities", n)
	}
	if n := count(`SELECT count(*) FROM sessions WHERE user_id IN ` + demo); n != 0 {
		t.Fatalf("%d demo sessions left behind", n)
	}
	// the features are all there
	for what, q := range map[string]string{
		"thread replies": `SELECT count(*) FROM messages WHERE sender_id IN ` + demo + ` AND stream_id <> conversation_id`,
		"reactions":      `SELECT count(*) FROM reactions WHERE user_id IN ` + demo,
		"pins":           `SELECT count(*) FROM pins p JOIN messages m ON m.id=p.message_id WHERE m.sender_id IN ` + demo,
		"files":          `SELECT count(*) FROM message_files f JOIN messages m ON m.id=f.message_id WHERE m.sender_id IN ` + demo,
		"mentions":       `SELECT count(*) FROM mentions x JOIN messages m ON m.id=x.message_id WHERE m.sender_id IN ` + demo,
		"edited":         `SELECT count(*) FROM messages WHERE sender_id IN ` + demo + ` AND edited_at IS NOT NULL`,
		"deleted":        `SELECT count(*) FROM messages WHERE sender_id IN ` + demo + ` AND deleted_at IS NOT NULL`,
		"Chinese text":   `SELECT count(*) FROM messages WHERE sender_id IN ` + demo + ` AND body LIKE '%工单%'`,
	} {
		if count(q) == 0 {
			t.Errorf("no %s", what)
		}
	}
	// every owner is in the private channel and has the DMs
	if n := count(`SELECT count(*) FROM users u WHERE u.role='owner' AND u.status='active' AND NOT EXISTS (
		SELECT 1 FROM conversation_members m JOIN conversations c ON c.id=m.conversation_id
		WHERE c.type='private_channel' AND c.name='leadership' AND m.user_id=u.id AND m.left_at IS NULL)`); n != 0 {
		t.Fatalf("%d owners are not in the private demo channel", n)
	}
	// spread over several days, newest last
	var oldest, newest time.Time
	if err := testPool.QueryRow(ctx, `SELECT min(created_at), max(created_at) FROM messages WHERE sender_id IN `+demo).Scan(&oldest, &newest); err != nil {
		t.Fatal(err)
	}
	if newest.Sub(oldest) < 4*24*time.Hour || time.Since(newest) < 10*time.Minute {
		t.Fatalf("not spread over the past days: %s .. %s", oldest, newest)
	}

	// running it again adds nothing
	before := count(`SELECT count(*) FROM messages WHERE sender_id IN ` + demo)
	files := count(`SELECT count(*) FROM files WHERE uploader_id IN ` + demo)
	rep2, err := testSrv.SeedDemo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rep2.Members != 0 || rep2.Messages != 0 {
		t.Fatalf("second run created things: %+v", rep2)
	}
	if after := count(`SELECT count(*) FROM messages WHERE sender_id IN ` + demo); after != before {
		t.Fatalf("messages %d -> %d", before, after)
	}
	if f := count(`SELECT count(*) FROM files WHERE uploader_id IN ` + demo); f != files {
		t.Fatalf("files %d -> %d", files, f)
	}
}
