package chat

// Dump and Load for MySQL (see dump.go): backups and restores, and moving
// between MySQL and the file store.

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"mcpserver/internal/memory"
)

// Dump implements Dumper.
func (s *MySQLStore) Dump(ctx context.Context) (*Dump, error) {
	d := &Dump{Version: DumpVersion, Archived: map[string]map[string]time.Time{}}
	var err error
	if d.Bots, err = s.ListBots(ctx); err != nil {
		return nil, err
	}
	if d.Images, err = s.ListImageBackends(ctx); err != nil {
		return nil, err
	}
	if d.Voices, err = s.ListTTSBackends(ctx); err != nil {
		return nil, err
	}
	if d.Listeners, err = s.ListSTTBackends(ctx); err != nil {
		return nil, err
	}
	if d.Films, err = s.ListVideoBackends(ctx); err != nil {
		return nil, err
	}
	if d.Settings, err = s.Settings(ctx); err != nil {
		return nil, err
	}
	if d.Autos, err = s.ListAutoReplies(ctx, ""); err != nil {
		return nil, err
	}
	if err := func() error {
		rows, err := s.db.QueryContext(ctx, `SELECT kind, rkey, value FROM chat_records`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r RecordRow
			if err := rows.Scan(&r.Kind, &r.Key, &r.Value); err != nil {
				return err
			}
			d.Records = append(d.Records, r)
		}
		return rows.Err()
	}(); err != nil {
		return nil, fmt.Errorf("records: %w", err)
	}
	each := func(q string, scan func(scanner) error) error {
		rows, err := s.db.QueryContext(ctx, q)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	if err := each(`SELECT hash, kind, user_id, email, data, created_by, expires_at, created_at FROM chat_tokens`, func(r scanner) error {
		var t TokenRecord
		var data sql.NullString
		if err := r.Scan(&t.Hash, &t.Kind, &t.UserID, &t.Email, &data, &t.CreatedBy, &t.ExpiresAt, &t.CreatedAt); err != nil {
			return err
		}
		t.Token.Data = data.String
		d.Tokens = append(d.Tokens, t)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("tokens: %w", err)
	}
	if err := each(`SELECT scope, period, input_tokens, output_tokens, calls, cache_read_tokens, cache_write_tokens FROM chat_usage`, func(r scanner) error {
		var u UsageRow
		if err := r.Scan(&u.Scope, &u.Period, &u.InputTokens, &u.OutputTokens, &u.Calls, &u.CacheReadTokens, &u.CacheWriteTokens); err != nil {
			return err
		}
		d.Usage = append(d.Usage, u)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("usage: %w", err)
	}
	if err := each(`SELECT `+userReadCols+` FROM chat_users`, func(r scanner) error {
		u, err := scanUser(r)
		if err != nil {
			return err
		}
		d.Users = append(d.Users, userRecord(u))
		return nil
	}); err != nil {
		return nil, fmt.Errorf("users: %w", err)
	}
	var convs []Conversation
	if err := each(`SELECT `+convCols+` FROM chat_conversations c`, func(r scanner) error {
		c, err := scanConv(r)
		if err != nil {
			return err
		}
		convs = append(convs, c)
		return nil
	}); err != nil {
		return nil, fmt.Errorf("conversations: %w", err)
	}
	for i := 0; i < len(convs); i += 500 { // IN (…) lists of a sensible size
		if err := s.loadParticipants(ctx, convs[i:min(i+500, len(convs))]); err != nil {
			return nil, err
		}
	}
	for _, c := range convs {
		d.Convs = append(d.Convs, convRecord(c))
	}
	if err := each(`SELECT user_id, conversation_id, archived_at FROM chat_user_archived`, func(r scanner) error {
		var u, c string
		var at time.Time
		if err := r.Scan(&u, &c, &at); err != nil {
			return err
		}
		if d.Archived[u] == nil {
			d.Archived[u] = map[string]time.Time{}
		}
		d.Archived[u][c] = at
		return nil
	}); err != nil {
		return nil, fmt.Errorf("archive marks: %w", err)
	}
	// Messages, a page at a time.
	for after := int64(0); ; {
		page, err := s.queryMessages(ctx, `SELECT `+msgCols+` FROM chat_messages m WHERE m.seq > ? ORDER BY m.seq LIMIT 2000`, false, after)
		if err != nil {
			return nil, fmt.Errorf("messages: %w", err)
		}
		if len(page) == 0 {
			break
		}
		d.Messages = append(d.Messages, page...)
		after = page[len(page)-1].Seq
	}
	var next sql.NullInt64
	_ = s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM chat_messages`).Scan(&next)
	d.Seq = next.Int64
	d.sort()
	return d, nil
}

// Load implements Dumper: one transaction, so a restore that fails part way
// leaves the database as it was.
func (s *MySQLStore) Load(ctx context.Context, d *Dump, replace bool) error {
	if d.Version > DumpVersion {
		return fmt.Errorf("this backup is from a newer version of the server; update first")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if !replace {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM chat_users) + (SELECT COUNT(*) FROM chat_conversations)`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrNotEmpty
		}
	}
	// Children first (foreign keys).
	for _, t := range []string{"chat_messages", "chat_participants", "chat_auto_replies", "chat_user_archived", "chat_conversations",
		"chat_users", "chat_bots", "chat_image_backends", "chat_tts_backends", "chat_stt_backends", "chat_video_backends",
		"chat_settings", "chat_records", "chat_tokens", "chat_usage"} {
		if _, err := tx.ExecContext(ctx, `DELETE FROM `+t); err != nil {
			return fmt.Errorf("empty %s: %w", t, err)
		}
	}
	exec := func(what, q string, args ...any) error {
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			return fmt.Errorf("restore %s: %w", what, err)
		}
		return nil
	}
	config := func(table, name string, v any, created, updated time.Time) error {
		blob, err := json.Marshal(v)
		if err != nil {
			return err
		}
		return exec(table, `INSERT INTO `+table+` (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)`, name, string(blob), orNow(created), orNow(updated))
	}
	for _, b := range d.Bots {
		cfg := b
		cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
		if err := config("chat_bots", b.Name, cfg, b.CreatedAt, b.UpdatedAt); err != nil {
			return err
		}
	}
	for _, c := range d.Images {
		cfg := c
		cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
		if err := config("chat_image_backends", c.Name, cfg, c.CreatedAt, c.UpdatedAt); err != nil {
			return err
		}
	}
	for _, c := range d.Voices {
		cfg := c
		cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
		if err := config("chat_tts_backends", c.Name, cfg, c.CreatedAt, c.UpdatedAt); err != nil {
			return err
		}
	}
	for _, c := range d.Listeners {
		cfg := c
		cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
		if err := config("chat_stt_backends", c.Name, cfg, c.CreatedAt, c.UpdatedAt); err != nil {
			return err
		}
	}
	for _, c := range d.Films {
		cfg := c
		cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
		if err := config("chat_video_backends", c.Name, cfg, c.CreatedAt, c.UpdatedAt); err != nil {
			return err
		}
	}
	for k, v := range d.Settings {
		if err := exec("settings", `INSERT INTO chat_settings (name, value, updated_at) VALUES (?, ?, ?)`, k, v, now()); err != nil {
			return err
		}
	}
	for _, r := range d.Records {
		if err := exec("records", `INSERT INTO chat_records (kind, rkey, value, updated_at) VALUES (?, ?, ?, ?)`, r.Kind, r.Key, r.Value, now()); err != nil {
			return err
		}
	}
	for _, t := range d.Tokens {
		if err := exec("tokens", `INSERT INTO chat_tokens (hash, kind, user_id, email, data, created_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			t.Hash, t.Kind, t.UserID, t.Email, t.Token.Data, t.CreatedBy, storedTime(t.ExpiresAt), orNow(t.CreatedAt)); err != nil {
			return err
		}
	}
	for _, u := range d.Usage {
		if err := exec("usage", `INSERT INTO chat_usage (scope, period, input_tokens, output_tokens, calls, cache_read_tokens, cache_write_tokens) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			u.Scope, u.Period, u.InputTokens, u.OutputTokens, u.Calls, u.CacheReadTokens, u.CacheWriteTokens); err != nil {
			return err
		}
	}
	for _, r := range d.Users {
		u := r.user()
		prof, err := json.Marshal(u.Profile)
		if err != nil {
			return err
		}
		var hash, mail sql.NullString
		if u.PasswordHash != "" {
			hash = sql.NullString{String: u.PasswordHash, Valid: true}
		}
		if u.Email != "" {
			mail = sql.NullString{String: u.Email, Valid: true}
		}
		if err := exec("users", `INSERT INTO chat_users (`+userCols+`, email, email_verified) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			u.ID, u.DisplayName, string(prof), u.IsAdmin, hash, orNow(u.CreatedAt), orNow(u.UpdatedAt), mail, u.EmailVerified); err != nil {
			return err
		}
	}
	convs := map[string]bool{}
	for _, r := range d.Convs {
		c := r.conv()
		convs[c.ID] = true
		meta, err := jsonOrNull(c.Metadata)
		if err != nil {
			return err
		}
		var desc, direct sql.NullString
		if c.Description != "" {
			desc = sql.NullString{String: c.Description, Valid: true}
		}
		if c.DirectKey != "" {
			direct = sql.NullString{String: c.DirectKey, Valid: true}
		}
		if err := exec("conversations", `INSERT INTO chat_conversations (id, kind, visibility, title, description, created_by, direct_key, metadata, archived_at, archived_by, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			c.ID, c.Kind, c.Visibility, c.Title, desc, c.CreatedBy, direct, meta, storedTimePtr(c.ArchivedAt), c.ArchivedBy, orNow(c.CreatedAt), orNow(c.UpdatedAt)); err != nil {
			return err
		}
		for _, p := range c.Participants {
			if err := exec("participants", `INSERT INTO chat_participants (conversation_id, kind, participant_id, display_name, joined_at) VALUES (?, ?, ?, ?, ?)`,
				c.ID, p.Kind, p.ID, p.Name, orNow(p.JoinedAt)); err != nil {
				return err
			}
		}
	}
	for _, a := range d.Autos {
		if !convs[a.ConversationID] {
			continue
		}
		blob, err := json.Marshal(a)
		if err != nil {
			return err
		}
		if err := exec("auto replies", `INSERT INTO chat_auto_replies (conversation_id, kind, participant_id, config, updated_at) VALUES (?, ?, ?, ?, ?)`,
			a.ConversationID, a.Kind, a.ID, string(blob), orNow(a.UpdatedAt)); err != nil {
			return err
		}
	}
	for u, m := range d.Archived {
		for c, at := range m {
			if !convs[c] {
				continue
			}
			if err := exec("archive marks", `INSERT INTO chat_user_archived (user_id, conversation_id, archived_at) VALUES (?, ?, ?)`, u, c, at); err != nil {
				return err
			}
		}
	}
	for _, m := range d.Messages {
		if !convs[m.ConversationID] {
			continue
		}
		data, err := jsonOrNull(m.Data)
		if err != nil {
			return err
		}
		var vec []byte
		if m.Kind == MsgMessage {
			vec = memory.EncodeVector(s.embedder.Embed(m.Content))
		}
		if err := exec("messages", `INSERT INTO chat_messages (seq, id, conversation_id, author_kind, author_id, author_name, kind, content, data, embedding, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			m.Seq, m.ID, m.ConversationID, m.AuthorKind, m.AuthorID, m.AuthorName, m.Kind, m.Content, data, vec, orNow(m.CreatedAt)); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	// New messages get numbers after every one the backup ever gave out.
	if d.Seq > 0 {
		_, _ = s.db.ExecContext(ctx, fmt.Sprintf(`ALTER TABLE chat_messages AUTO_INCREMENT = %d`, d.Seq+1))
	}
	return nil
}

// storedTimePtr is storedTime for a time that may be absent.
func storedTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return storedTime(*t)
}

func orNow(t time.Time) time.Time {
	if t.IsZero() {
		return now()
	}
	return storedTime(t)
}

var (
	_ Dumper = (*MySQLStore)(nil)
	_ Dumper = (*MemStore)(nil)
	_ Dumper = (*FileStore)(nil)
)
