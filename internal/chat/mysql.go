package chat

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"mcpserver/internal/ids"
	"mcpserver/internal/imagegen"
	"mcpserver/internal/memory"
	"mcpserver/internal/stt"
	"mcpserver/internal/tts"
	"mcpserver/internal/videogen"
)

// MySQLStore keeps chat data in four InnoDB tables. It shares the memory
// store's connection pool. Message similarity search scans the newest
// ScanLimit in-scope messages and ranks them in Go (no vector index needed).
// Ping checks the database answers (the health check).
func (s *MySQLStore) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

type MySQLStore struct {
	db        *sql.DB
	embedder  memory.Embedder
	ScanLimit int
}

var chatSchema = []string{
	`CREATE TABLE IF NOT EXISTS chat_bots (
		name       VARCHAR(64) NOT NULL,
		config     MEDIUMTEXT  NOT NULL,
		created_at DATETIME(6) NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_conversations (
		id         CHAR(36)     NOT NULL,
		title      VARCHAR(255) NOT NULL DEFAULT '',
		metadata   TEXT         NULL,
		created_at DATETIME(6)  NOT NULL,
		updated_at DATETIME(6)  NOT NULL,
		PRIMARY KEY (id),
		KEY idx_chat_conversations_updated (updated_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_participants (
		conversation_id CHAR(36)     NOT NULL,
		kind            VARCHAR(8)   NOT NULL,
		participant_id  VARCHAR(191) NOT NULL,
		display_name    VARCHAR(255) NOT NULL DEFAULT '',
		joined_at       DATETIME(6)  NOT NULL,
		PRIMARY KEY (conversation_id, kind, participant_id),
		KEY idx_chat_participants_who (kind, participant_id),
		CONSTRAINT fk_chat_participants_conv FOREIGN KEY (conversation_id)
			REFERENCES chat_conversations (id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_messages (
		seq             BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		id              CHAR(36)     NOT NULL,
		conversation_id CHAR(36)     NOT NULL,
		author_kind     VARCHAR(8)   NOT NULL,
		author_id       VARCHAR(191) NOT NULL,
		author_name     VARCHAR(255) NOT NULL DEFAULT '',
		kind            VARCHAR(16)  NOT NULL,
		content         MEDIUMTEXT   NOT NULL,
		data            TEXT         NULL,
		embedding       MEDIUMBLOB   NULL,
		created_at      DATETIME(6)  NOT NULL,
		PRIMARY KEY (seq),
		UNIQUE KEY uq_chat_messages_id (id),
		KEY idx_chat_messages_conv (conversation_id, seq),
		KEY idx_chat_messages_author (author_kind, author_id),
		CONSTRAINT fk_chat_messages_conv FOREIGN KEY (conversation_id)
			REFERENCES chat_conversations (id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_image_backends (
		name       VARCHAR(64) NOT NULL,
		config     MEDIUMTEXT  NOT NULL,
		created_at DATETIME(6) NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_tts_backends (
		name       VARCHAR(64) NOT NULL,
		config     MEDIUMTEXT  NOT NULL,
		created_at DATETIME(6) NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_stt_backends (
		name       VARCHAR(64) NOT NULL,
		config     MEDIUMTEXT  NOT NULL,
		created_at DATETIME(6) NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_video_backends (
		name       VARCHAR(64) NOT NULL,
		config     MEDIUMTEXT  NOT NULL,
		created_at DATETIME(6) NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_auto_replies (
		conversation_id CHAR(36)     NOT NULL,
		kind            VARCHAR(8)   NOT NULL,
		participant_id  VARCHAR(191) NOT NULL,
		config          TEXT         NOT NULL,
		updated_at      DATETIME(6)  NOT NULL,
		PRIMARY KEY (conversation_id, kind, participant_id),
		CONSTRAINT fk_chat_auto_conv FOREIGN KEY (conversation_id)
			REFERENCES chat_conversations (id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_settings (
		name       VARCHAR(64) NOT NULL,
		value      TEXT        NOT NULL,
		updated_at DATETIME(6) NOT NULL,
		PRIMARY KEY (name)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_records (
		kind       VARCHAR(32)  NOT NULL,
		rkey       VARCHAR(255) NOT NULL,
		value      MEDIUMTEXT   NOT NULL,
		updated_at DATETIME(6)  NOT NULL,
		PRIMARY KEY (kind, rkey)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_bin`,
	`CREATE TABLE IF NOT EXISTS chat_tokens (
		hash       CHAR(64)     NOT NULL,
		kind       VARCHAR(16)  NOT NULL,
		user_id    VARCHAR(191) NOT NULL DEFAULT '',
		email      VARCHAR(254) NOT NULL DEFAULT '',
		data       TEXT         NULL,
		created_by VARCHAR(191) NOT NULL DEFAULT '',
		expires_at DATETIME(6)  NOT NULL,
		created_at DATETIME(6)  NOT NULL,
		PRIMARY KEY (hash),
		KEY idx_chat_tokens_user (kind, user_id),
		KEY idx_chat_tokens_expires (expires_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_usage (
		scope         VARCHAR(200) NOT NULL,
		period        VARCHAR(10)  NOT NULL,
		input_tokens  BIGINT       NOT NULL DEFAULT 0,
		output_tokens BIGINT       NOT NULL DEFAULT 0,
		calls         BIGINT       NOT NULL DEFAULT 0,
		cache_read_tokens  BIGINT  NOT NULL DEFAULT 0,
		cache_write_tokens BIGINT  NOT NULL DEFAULT 0,
		PRIMARY KEY (scope, period),
		KEY idx_chat_usage_period (period)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_user_archived (
		user_id         VARCHAR(191) NOT NULL,
		conversation_id CHAR(36)     NOT NULL,
		archived_at     DATETIME(6)  NOT NULL,
		PRIMARY KEY (user_id, conversation_id),
		CONSTRAINT fk_chat_user_archived_conv FOREIGN KEY (conversation_id)
			REFERENCES chat_conversations (id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS chat_users (
		id            VARCHAR(191) NOT NULL,
		display_name  VARCHAR(255) NOT NULL DEFAULT '',
		profile       TEXT         NULL,
		is_admin      TINYINT(1)   NOT NULL DEFAULT 0,
		password_hash VARCHAR(255) NULL,
		created_at    DATETIME(6)  NOT NULL,
		updated_at    DATETIME(6)  NOT NULL,
		PRIMARY KEY (id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

// chatUpgrades bring tables created by earlier versions up to date. Errors
// for columns or indexes that already exist are ignored.
var chatUpgrades = []string{
	`ALTER TABLE chat_conversations ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'group'`,
	`ALTER TABLE chat_conversations ADD COLUMN visibility VARCHAR(16) NOT NULL DEFAULT 'private'`,
	`ALTER TABLE chat_conversations ADD COLUMN description TEXT NULL`,
	`ALTER TABLE chat_conversations ADD COLUMN created_by VARCHAR(191) NOT NULL DEFAULT ''`,
	`ALTER TABLE chat_conversations ADD COLUMN direct_key VARCHAR(191) NULL`,
	`ALTER TABLE chat_conversations ADD UNIQUE KEY uq_chat_conversations_direct (direct_key)`,
	`ALTER TABLE chat_conversations ADD KEY idx_chat_conversations_kind (kind, visibility, updated_at)`,
	`ALTER TABLE chat_conversations ADD COLUMN archived_at DATETIME(6) NULL`,
	`ALTER TABLE chat_conversations ADD COLUMN archived_by VARCHAR(191) NOT NULL DEFAULT ''`,
	`ALTER TABLE chat_users ADD COLUMN email VARCHAR(254) NULL`,
	`ALTER TABLE chat_usage ADD COLUMN cache_read_tokens BIGINT NOT NULL DEFAULT 0`,
	`ALTER TABLE chat_usage ADD COLUMN cache_write_tokens BIGINT NOT NULL DEFAULT 0`,
	`ALTER TABLE chat_users ADD COLUMN email_verified TINYINT(1) NOT NULL DEFAULT 0`,
	`ALTER TABLE chat_users ADD UNIQUE KEY uq_chat_users_email (email)`,
}

func NewMySQLStore(ctx context.Context, db *sql.DB, e memory.Embedder, migrate bool) (*MySQLStore, error) {
	if migrate {
		for _, stmt := range chatSchema {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return nil, fmt.Errorf("chat migrate: %w", err)
			}
		}
		for _, stmt := range chatUpgrades {
			if _, err := db.ExecContext(ctx, stmt); err != nil && !alreadyApplied(err) {
				return nil, fmt.Errorf("chat migrate: %w", err)
			}
		}
	}
	if e == nil {
		e = memory.HashEmbedder{}
	}
	return &MySQLStore{db: db, embedder: e, ScanLimit: 5000}, nil
}

// ---------------------------------------------------------------- bots

func (s *MySQLStore) UpsertBot(ctx context.Context, b Bot) (Bot, error) {
	t := now()
	cfg := b
	cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
	blob, err := json.Marshal(cfg)
	if err != nil {
		return Bot{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_bots (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		b.Name, string(blob), t, t); err != nil {
		return Bot{}, fmt.Errorf("upsert bot: %w", err)
	}
	return s.GetBot(ctx, b.Name)
}

func (s *MySQLStore) GetBot(ctx context.Context, name string) (Bot, error) {
	row := s.db.QueryRowContext(ctx, `SELECT config, created_at, updated_at FROM chat_bots WHERE name = ?`, name)
	b, err := scanBot(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Bot{}, ErrNotFound
	}
	return b, err
}

func (s *MySQLStore) ListBots(ctx context.Context) ([]Bot, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT config, created_at, updated_at FROM chat_bots ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Bot{}
	for rows.Next() {
		b, err := scanBot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteBot(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_bots WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type scanner interface{ Scan(dest ...any) error }

func scanBot(r scanner) (Bot, error) {
	var (
		cfg     string
		created time.Time
		updated time.Time
		b       Bot
	)
	if err := r.Scan(&cfg, &created, &updated); err != nil {
		return Bot{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &b); err != nil {
		return Bot{}, fmt.Errorf("bot config: %w", err)
	}
	b.CreatedAt, b.UpdatedAt = created, updated
	return b, nil
}

// ---------------------------------------------------------------- image generators

func (s *MySQLStore) UpsertImageBackend(ctx context.Context, c imagegen.Config) (imagegen.Config, error) {
	t := now()
	cfg := c
	cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
	blob, err := json.Marshal(cfg)
	if err != nil {
		return imagegen.Config{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_image_backends (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		c.Name, string(blob), t, t); err != nil {
		return imagegen.Config{}, fmt.Errorf("save image generator: %w", err)
	}
	return s.GetImageBackend(ctx, c.Name)
}

func (s *MySQLStore) GetImageBackend(ctx context.Context, name string) (imagegen.Config, error) {
	c, err := scanImageBackend(s.db.QueryRowContext(ctx,
		`SELECT config, created_at, updated_at FROM chat_image_backends WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return imagegen.Config{}, ErrNotFound
	}
	return c, err
}

func (s *MySQLStore) ListImageBackends(ctx context.Context) ([]imagegen.Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT config, created_at, updated_at FROM chat_image_backends ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []imagegen.Config{}
	for rows.Next() {
		c, err := scanImageBackend(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteImageBackend(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_image_backends WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanImageBackend(r scanner) (imagegen.Config, error) {
	var (
		cfg              string
		created, updated time.Time
		c                imagegen.Config
	)
	if err := r.Scan(&cfg, &created, &updated); err != nil {
		return imagegen.Config{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return imagegen.Config{}, fmt.Errorf("image generator config: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = created, updated
	return c, nil
}

// ---------------------------------------------------------------- TTS servers

func (s *MySQLStore) UpsertTTSBackend(ctx context.Context, c tts.Config) (tts.Config, error) {
	t := now()
	cfg := c
	cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
	blob, err := json.Marshal(cfg)
	if err != nil {
		return tts.Config{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_tts_backends (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		c.Name, string(blob), t, t); err != nil {
		return tts.Config{}, fmt.Errorf("save voice server: %w", err)
	}
	return s.GetTTSBackend(ctx, c.Name)
}

func (s *MySQLStore) GetTTSBackend(ctx context.Context, name string) (tts.Config, error) {
	c, err := scanTTSBackend(s.db.QueryRowContext(ctx,
		`SELECT config, created_at, updated_at FROM chat_tts_backends WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return tts.Config{}, ErrNotFound
	}
	return c, err
}

func (s *MySQLStore) ListTTSBackends(ctx context.Context) ([]tts.Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT config, created_at, updated_at FROM chat_tts_backends ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []tts.Config{}
	for rows.Next() {
		c, err := scanTTSBackend(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteTTSBackend(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_tts_backends WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanTTSBackend(r scanner) (tts.Config, error) {
	var (
		cfg              string
		created, updated time.Time
		c                tts.Config
	)
	if err := r.Scan(&cfg, &created, &updated); err != nil {
		return tts.Config{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return tts.Config{}, fmt.Errorf("voice server config: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = created, updated
	return c, nil
}

func (s *MySQLStore) UpsertSTTBackend(ctx context.Context, c stt.Config) (stt.Config, error) {
	t := now()
	cfg := c
	cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
	blob, err := json.Marshal(cfg)
	if err != nil {
		return stt.Config{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_stt_backends (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		c.Name, string(blob), t, t); err != nil {
		return stt.Config{}, fmt.Errorf("save speech recognition server: %w", err)
	}
	return s.GetSTTBackend(ctx, c.Name)
}

func (s *MySQLStore) GetSTTBackend(ctx context.Context, name string) (stt.Config, error) {
	c, err := scanSTTBackend(s.db.QueryRowContext(ctx,
		`SELECT config, created_at, updated_at FROM chat_stt_backends WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return stt.Config{}, ErrNotFound
	}
	return c, err
}

func (s *MySQLStore) ListSTTBackends(ctx context.Context) ([]stt.Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT config, created_at, updated_at FROM chat_stt_backends ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []stt.Config{}
	for rows.Next() {
		c, err := scanSTTBackend(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteSTTBackend(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_stt_backends WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanSTTBackend(r scanner) (stt.Config, error) {
	var (
		cfg              string
		created, updated time.Time
		c                stt.Config
	)
	if err := r.Scan(&cfg, &created, &updated); err != nil {
		return stt.Config{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return stt.Config{}, fmt.Errorf("speech recognition server config: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = created, updated
	return c, nil
}

// ---------------------------------------------------------------- auto replies

func (s *MySQLStore) SetAutoReply(ctx context.Context, a AutoReply) (AutoReply, error) {
	if !convIDFits(a.ConversationID) {
		return AutoReply{}, ErrNotFound
	}
	a.UpdatedAt = now()
	blob, err := json.Marshal(a)
	if err != nil {
		return AutoReply{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_auto_replies (conversation_id, kind, participant_id, config, updated_at) VALUES (?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		a.ConversationID, a.Kind, a.ID, string(blob), a.UpdatedAt); err != nil {
		var me *mysql.MySQLError
		if errors.As(err, &me) && me.Number == 1452 { // foreign key: no such conversation
			return AutoReply{}, ErrNotFound
		}
		return AutoReply{}, fmt.Errorf("save auto reply: %w", err)
	}
	return a, nil
}

func (s *MySQLStore) DeleteAutoReply(ctx context.Context, convID, kind, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_auto_replies WHERE conversation_id = ? AND kind = ? AND participant_id = ?`, convID, kind, id)
	return err
}

func (s *MySQLStore) ListAutoReplies(ctx context.Context, convID string) ([]AutoReply, error) {
	q, args := `SELECT config FROM chat_auto_replies ORDER BY conversation_id, kind, participant_id`, []any{}
	if convID != "" {
		q, args = `SELECT config FROM chat_auto_replies WHERE conversation_id = ? ORDER BY kind, participant_id`, []any{convID}
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AutoReply{}
	for rows.Next() {
		var blob string
		if err := rows.Scan(&blob); err != nil {
			return nil, err
		}
		var a AutoReply
		if err := json.Unmarshal([]byte(blob), &a); err != nil {
			return nil, fmt.Errorf("auto reply config: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- video generators

func (s *MySQLStore) UpsertVideoBackend(ctx context.Context, c videogen.Config) (videogen.Config, error) {
	t := now()
	cfg := c
	cfg.CreatedAt, cfg.UpdatedAt = time.Time{}, time.Time{}
	blob, err := json.Marshal(cfg)
	if err != nil {
		return videogen.Config{}, err
	}
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_video_backends (name, config, created_at, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE config = VALUES(config), updated_at = VALUES(updated_at)`,
		c.Name, string(blob), t, t); err != nil {
		return videogen.Config{}, fmt.Errorf("save video generator: %w", err)
	}
	return s.GetVideoBackend(ctx, c.Name)
}

func (s *MySQLStore) GetVideoBackend(ctx context.Context, name string) (videogen.Config, error) {
	c, err := scanVideoBackend(s.db.QueryRowContext(ctx,
		`SELECT config, created_at, updated_at FROM chat_video_backends WHERE name = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return videogen.Config{}, ErrNotFound
	}
	return c, err
}

func (s *MySQLStore) ListVideoBackends(ctx context.Context) ([]videogen.Config, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT config, created_at, updated_at FROM chat_video_backends ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []videogen.Config{}
	for rows.Next() {
		c, err := scanVideoBackend(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteVideoBackend(ctx context.Context, name string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_video_backends WHERE name = ?`, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanVideoBackend(r scanner) (videogen.Config, error) {
	var (
		cfg              string
		created, updated time.Time
		c                videogen.Config
	)
	if err := r.Scan(&cfg, &created, &updated); err != nil {
		return videogen.Config{}, err
	}
	if err := json.Unmarshal([]byte(cfg), &c); err != nil {
		return videogen.Config{}, fmt.Errorf("video generator config: %w", err)
	}
	c.CreatedAt, c.UpdatedAt = created, updated
	return c, nil
}

// ---------------------------------------------------------------- users

const userCols = `id, display_name, profile, is_admin, password_hash, created_at, updated_at`

// userReadCols adds the email columns (written separately, by SetUserEmail).
const userReadCols = userCols + `, email, email_verified`

func (s *MySQLStore) CreateUser(ctx context.Context, u User) (User, error) {
	t := now()
	u.CreatedAt, u.UpdatedAt = t, t
	prof, err := json.Marshal(u.Profile)
	if err != nil {
		return User{}, err
	}
	var hash sql.NullString
	if u.PasswordHash != "" {
		hash = sql.NullString{String: u.PasswordHash, Valid: true}
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO chat_users (`+userCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		u.ID, u.DisplayName, string(prof), u.IsAdmin, hash, t, t)
	if isDuplicate(err) {
		return User{}, ErrExists
	}
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return u, nil
}

func (s *MySQLStore) UpdateUser(ctx context.Context, u User) (User, error) {
	prof, err := json.Marshal(u.Profile)
	if err != nil {
		return User{}, err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE chat_users SET display_name = ?, profile = ?, updated_at = ? WHERE id = ?`,
		u.DisplayName, string(prof), now(), u.ID)
	if err != nil {
		return User{}, fmt.Errorf("update user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetUser(ctx, u.ID); err != nil {
			return User{}, err
		}
	}
	return s.GetUser(ctx, u.ID)
}

func (s *MySQLStore) GetUser(ctx context.Context, id string) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userReadCols+` FROM chat_users WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *MySQLStore) SetUserAdmin(ctx context.Context, id string, admin bool) error {
	return s.updateUserRow(ctx, id, `UPDATE chat_users SET is_admin = ?, updated_at = ? WHERE id = ?`, admin, now(), id)
}

func (s *MySQLStore) SetUserPassword(ctx context.Context, id, hash string) error {
	return s.updateUserRow(ctx, id, `UPDATE chat_users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, now(), id)
}

func (s *MySQLStore) updateUserRow(ctx context.Context, id, q string, args ...any) error {
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetUser(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

// DeleteUser removes the account and what hangs off it, in one transaction.
func (s *MySQLStore) DeleteUser(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // a no-op once committed
	res, err := tx.ExecContext(ctx, `DELETE FROM chat_users WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("delete user: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	for _, q := range []string{
		`DELETE FROM chat_user_archived WHERE user_id = ?`,
		`DELETE FROM chat_tokens WHERE user_id = ?`,
		`DELETE FROM chat_auto_replies WHERE kind = 'user' AND participant_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, id); err != nil {
			return fmt.Errorf("delete user: %w", err)
		}
	}
	return tx.Commit()
}

func (s *MySQLStore) AddUsage(ctx context.Context, scope, period string, t TokenCount) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_usage (scope, period, input_tokens, output_tokens, calls, cache_read_tokens, cache_write_tokens) VALUES (?, ?, ?, ?, 1, ?, ?)
		 ON DUPLICATE KEY UPDATE input_tokens = input_tokens + VALUES(input_tokens),
		   output_tokens = output_tokens + VALUES(output_tokens), calls = calls + 1,
		   cache_read_tokens = cache_read_tokens + VALUES(cache_read_tokens),
		   cache_write_tokens = cache_write_tokens + VALUES(cache_write_tokens)`, scope, period, t.In, t.Out, t.CacheRead, t.CacheWrite)
	return err
}

func (s *MySQLStore) GetUsage(ctx context.Context, scope, period string) (UsageRow, error) {
	r := UsageRow{Scope: scope, Period: period}
	err := s.db.QueryRowContext(ctx, `SELECT input_tokens, output_tokens, calls, cache_read_tokens, cache_write_tokens FROM chat_usage WHERE scope = ? AND period = ?`, scope, period).
		Scan(&r.InputTokens, &r.OutputTokens, &r.Calls, &r.CacheReadTokens, &r.CacheWriteTokens)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	return r, err
}

func (s *MySQLStore) ListUsage(ctx context.Context, period string) ([]UsageRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT scope, period, input_tokens, output_tokens, calls, cache_read_tokens, cache_write_tokens FROM chat_usage WHERE period = ? ORDER BY scope`, period)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageRow{}
	for rows.Next() {
		var r UsageRow
		if err := rows.Scan(&r.Scope, &r.Period, &r.InputTokens, &r.OutputTokens, &r.Calls, &r.CacheReadTokens, &r.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteUsage(ctx context.Context, scope string) error {
	if scope == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chat_usage`)
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_usage WHERE scope = ?`, scope)
	return err
}

func (s *MySQLStore) UsageScopes(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT scope FROM chat_usage ORDER BY scope`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var sc string
		if err := rows.Scan(&sc); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *MySQLStore) Settings(ctx context.Context) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name, value FROM chat_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *MySQLStore) SetSetting(ctx context.Context, name, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_settings (name, value, updated_at) VALUES (?, ?, ?)
		 ON DUPLICATE KEY UPDATE value = VALUES(value), updated_at = VALUES(updated_at)`, name, value, now())
	return err
}

func (s *MySQLStore) PutRecord(ctx context.Context, kind, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_records (kind, rkey, value, updated_at) VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE value = VALUES(value), updated_at = VALUES(updated_at)`, kind, key, value, now())
	return err
}

func (s *MySQLStore) DeleteRecord(ctx context.Context, kind, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_records WHERE kind = ? AND rkey = ?`, kind, key)
	return err
}

// likePrefix escapes a prefix for LIKE.
func likePrefix(p string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
}

func (s *MySQLStore) Records(ctx context.Context, kind, prefix string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT rkey, value FROM chat_records WHERE kind = ? AND rkey LIKE ?`, kind, likePrefix(prefix))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

func (s *MySQLStore) DeleteRecords(ctx context.Context, kind, prefix string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_records WHERE kind = ? AND rkey LIKE ?`, kind, likePrefix(prefix))
	return err
}

func (s *MySQLStore) SetUserEmail(ctx context.Context, id, email string, verified bool) error {
	var v sql.NullString
	if email != "" {
		v = sql.NullString{String: strings.ToLower(email), Valid: true}
	}
	_, err := s.db.ExecContext(ctx, `UPDATE chat_users SET email = ?, email_verified = ?, updated_at = ? WHERE id = ?`, v, verified && email != "", now(), id)
	if isDuplicate(err) {
		return ErrExists
	}
	if err != nil {
		return fmt.Errorf("set email: %w", err)
	}
	_, err = s.GetUser(ctx, id)
	return err
}

func (s *MySQLStore) UserByEmail(ctx context.Context, email string) (User, error) {
	u, err := scanUser(s.db.QueryRowContext(ctx, `SELECT `+userReadCols+` FROM chat_users WHERE email = ?`, strings.ToLower(email)))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

func (s *MySQLStore) SaveToken(ctx context.Context, t Token) error {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM chat_tokens WHERE expires_at < ?`, now()) // tidy up
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_tokens (hash, kind, user_id, email, data, created_by, expires_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		t.Hash, t.Kind, t.UserID, t.Email, t.Data, t.CreatedBy, storedTime(t.ExpiresAt), now())
	return err
}

func (s *MySQLStore) GetToken(ctx context.Context, hash string) (Token, error) {
	var t Token
	var data sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT hash, kind, user_id, email, data, created_by, expires_at, created_at FROM chat_tokens WHERE hash = ? AND expires_at > ?`, hash, now()).
		Scan(&t.Hash, &t.Kind, &t.UserID, &t.Email, &data, &t.CreatedBy, &t.ExpiresAt, &t.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Token{}, ErrNotFound
	}
	t.Data = data.String
	return t, err
}

func (s *MySQLStore) DeleteToken(ctx context.Context, hash string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_tokens WHERE hash = ?`, hash)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound // someone else used it first
	}
	return nil
}

func (s *MySQLStore) DeleteUserTokens(ctx context.Context, kind, userID string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM chat_tokens WHERE kind = ? AND user_id = ?`, kind, userID)
	return err
}

func (s *MySQLStore) ListUsers(ctx context.Context, limit int) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+userReadCols+` FROM chat_users ORDER BY id LIMIT ?`, clampLimit(limit, 200, 1000))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func scanUser(r scanner) (User, error) {
	var (
		u    User
		prof sql.NullString
		hash sql.NullString
		mail sql.NullString
	)
	if err := r.Scan(&u.ID, &u.DisplayName, &prof, &u.IsAdmin, &hash, &u.CreatedAt, &u.UpdatedAt, &mail, &u.EmailVerified); err != nil {
		return User{}, err
	}
	u.Email = mail.String
	if prof.Valid && prof.String != "" {
		if err := json.Unmarshal([]byte(prof.String), &u.Profile); err != nil {
			return User{}, fmt.Errorf("user %s profile: %w", u.ID, err)
		}
	}
	u.PasswordHash = hash.String
	return u, nil
}

// ---------------------------------------------------------------- conversations

const convCols = `c.id, c.kind, c.visibility, c.title, c.description, c.created_by, c.direct_key, c.metadata, c.archived_at, c.archived_by, c.created_at, c.updated_at`

func (s *MySQLStore) CreateConversation(ctx context.Context, c Conversation) (Conversation, error) {
	t := now()
	c.ID = ids.New()
	c.CreatedAt, c.UpdatedAt = t, t
	meta, err := jsonOrNull(c.Metadata)
	if err != nil {
		return Conversation{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback() //nolint:errcheck

	var desc, direct sql.NullString
	if c.Description != "" {
		desc = sql.NullString{String: c.Description, Valid: true}
	}
	if c.DirectKey != "" {
		direct = sql.NullString{String: c.DirectKey, Valid: true}
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO chat_conversations (id, kind, visibility, title, description, created_by, direct_key, metadata, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.ID, c.Kind, c.Visibility, c.Title, desc, c.CreatedBy, direct, meta, t, t); err != nil {
		if isDuplicate(err) {
			return Conversation{}, ErrExists
		}
		return Conversation{}, fmt.Errorf("insert conversation: %w", err)
	}
	ps := []Participant{}
	for _, p := range c.Participants {
		if (&Conversation{Participants: ps}).IsMember(p.Kind, p.ID) {
			continue
		}
		p.JoinedAt = t
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO chat_participants (conversation_id, kind, participant_id, display_name, joined_at) VALUES (?, ?, ?, ?, ?)`,
			c.ID, p.Kind, p.ID, p.Name, t); err != nil {
			return Conversation{}, fmt.Errorf("insert participant: %w", err)
		}
		ps = append(ps, p)
	}
	if err := tx.Commit(); err != nil {
		return Conversation{}, err
	}
	c.Participants = ps
	return c, nil
}

func (s *MySQLStore) GetDirect(ctx context.Context, key string) (Conversation, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM chat_conversations WHERE direct_key = ?`, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	return s.GetConversation(ctx, id)
}

func (s *MySQLStore) GetConversation(ctx context.Context, id string) (Conversation, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+convCols+` FROM chat_conversations c WHERE c.id = ?`, id)
	c, err := scanConv(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	convs := []Conversation{c}
	if err := s.loadParticipants(ctx, convs); err != nil {
		return Conversation{}, err
	}
	return convs[0], nil
}

func (s *MySQLStore) ListConversations(ctx context.Context, f ConversationFilter) ([]Conversation, error) {
	q := `SELECT ` + convCols + ` FROM chat_conversations c`
	var args []any
	if f.ParticipantID != "" {
		q += ` JOIN chat_participants p ON p.conversation_id = c.id AND p.kind = ? AND p.participant_id = ?`
		args = append(args, f.ParticipantKind, f.ParticipantID)
	}
	var where []string
	if f.Kind != "" {
		where = append(where, `c.kind = ?`)
		args = append(args, f.Kind)
	}
	if f.Visibility != "" {
		where = append(where, `c.visibility = ?`)
		args = append(args, f.Visibility)
	}
	if !f.Before.IsZero() {
		where = append(where, `c.updated_at < ?`)
		args = append(args, f.Before.UTC())
	}
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, ` AND `)
	}
	q += ` ORDER BY c.updated_at DESC, c.id DESC LIMIT ?`
	args = append(args, clampLimit(f.Limit, 20, 200))

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer rows.Close()
	out := []Conversation{}
	for rows.Next() {
		c, err := scanConv(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.loadParticipants(ctx, out)
}

func (s *MySQLStore) loadParticipants(ctx context.Context, convs []Conversation) error {
	if len(convs) == 0 {
		return nil
	}
	idx := map[string]int{}
	args := make([]any, len(convs))
	for i, c := range convs {
		idx[c.ID] = i
		args[i] = c.ID
		convs[i].Participants = []Participant{}
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT conversation_id, kind, participant_id, display_name, joined_at FROM chat_participants
		 WHERE conversation_id IN (`+placeholders(len(convs))+`) ORDER BY joined_at, kind, participant_id`, args...)
	if err != nil {
		return fmt.Errorf("load participants: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var cid string
		var p Participant
		if err := rows.Scan(&cid, &p.Kind, &p.ID, &p.Name, &p.JoinedAt); err != nil {
			return err
		}
		if i, ok := idx[cid]; ok {
			convs[i].Participants = append(convs[i].Participants, p)
		}
	}
	return rows.Err()
}

func scanConv(r scanner) (Conversation, error) {
	var c Conversation
	var desc, direct, meta sql.NullString
	var archived sql.NullTime
	if err := r.Scan(&c.ID, &c.Kind, &c.Visibility, &c.Title, &desc, &c.CreatedBy, &direct, &meta, &archived, &c.ArchivedBy, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return Conversation{}, err
	}
	if archived.Valid {
		t := archived.Time
		c.ArchivedAt = &t
	}
	c.Description, c.DirectKey = desc.String, direct.String
	if meta.Valid && meta.String != "" {
		if err := json.Unmarshal([]byte(meta.String), &c.Metadata); err != nil {
			return Conversation{}, fmt.Errorf("conversation %s metadata: %w", c.ID, err)
		}
	}
	return c, nil
}

func (s *MySQLStore) AddParticipant(ctx context.Context, convID string, p Participant) error {
	if !convIDFits(convID) {
		return ErrNotFound
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_participants (conversation_id, kind, participant_id, display_name, joined_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE display_name = IF(VALUES(display_name) = '', display_name, VALUES(display_name))`,
		convID, p.Kind, p.ID, p.Name, now())
	return mapFKErr(err)
}

func (s *MySQLStore) RemoveParticipant(ctx context.Context, convID, kind, id string) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM chat_participants WHERE conversation_id = ? AND kind = ? AND participant_id = ?`, convID, kind, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *MySQLStore) DeleteConversation(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_conversations WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *MySQLStore) SetConversationArchived(ctx context.Context, id string, at *time.Time, by string) error {
	var when sql.NullTime
	if at != nil {
		when = sql.NullTime{Time: storedTime(*at), Valid: true}
	} else {
		by = ""
	}
	res, err := s.db.ExecContext(ctx, `UPDATE chat_conversations SET archived_at = ?, archived_by = ? WHERE id = ?`, when, by, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Nothing changed or no such conversation: tell them apart.
		if _, err := s.GetConversation(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *MySQLStore) SetUserArchived(ctx context.Context, userID, convID string, archived bool) error {
	if !convIDFits(convID) {
		return ErrNotFound
	}
	if !archived {
		_, err := s.db.ExecContext(ctx, `DELETE FROM chat_user_archived WHERE user_id = ? AND conversation_id = ?`, userID, convID)
		return err
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_user_archived (user_id, conversation_id, archived_at) VALUES (?, ?, ?)
		 ON DUPLICATE KEY UPDATE archived_at = archived_at`, userID, convID, now())
	return mapFKErr(err)
}

func (s *MySQLStore) UserArchived(ctx context.Context, userID string) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT conversation_id, archived_at FROM chat_user_archived WHERE user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var t time.Time
		if err := rows.Scan(&id, &t); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- messages

func (s *MySQLStore) UpdateMessage(ctx context.Context, m Message) (Message, error) {
	data, err := jsonOrNull(cloneData(m.Data))
	if err != nil {
		return Message{}, err
	}
	old, err := s.GetMessage(ctx, m.ConversationID, m.ID)
	if err != nil {
		return Message{}, err
	}
	if old.Content == m.Content { // only Data changed (reactions): no new embedding
		if _, err := s.db.ExecContext(ctx, `UPDATE chat_messages SET data = ? WHERE id = ? AND conversation_id = ?`,
			data, m.ID, m.ConversationID); err != nil {
			return Message{}, err
		}
		return s.GetMessage(ctx, m.ConversationID, m.ID)
	}
	var vec []byte
	if old.Kind == MsgMessage {
		vec = memory.EncodeVector(s.embedder.Embed(m.Content))
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE chat_messages SET content = ?, data = ?, embedding = ? WHERE id = ? AND conversation_id = ?`,
		m.Content, data, vec, m.ID, m.ConversationID); err != nil {
		return Message{}, err
	}
	return s.GetMessage(ctx, m.ConversationID, m.ID)
}

func (s *MySQLStore) AppendMessage(ctx context.Context, m Message) (Message, error) {
	if !convIDFits(m.ConversationID) {
		return Message{}, ErrNotFound
	}
	m.ID = ids.New()
	m.CreatedAt = now()
	m.Data = cloneData(m.Data)
	data, err := jsonOrNull(m.Data)
	if err != nil {
		return Message{}, err
	}
	var vec []byte
	if m.Kind == MsgMessage {
		vec = memory.EncodeVector(s.embedder.Embed(m.Content))
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, err
	}
	defer tx.Rollback() //nolint:errcheck

	res, err := tx.ExecContext(ctx,
		`INSERT INTO chat_messages (id, conversation_id, author_kind, author_id, author_name, kind, content, data, embedding, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ConversationID, m.AuthorKind, m.AuthorID, m.AuthorName, m.Kind, m.Content, data, vec, m.CreatedAt)
	if err != nil {
		return Message{}, mapFKErr(err)
	}
	if m.Seq, err = res.LastInsertId(); err != nil {
		return Message{}, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chat_conversations SET updated_at = ? WHERE id = ?`, m.CreatedAt, m.ConversationID); err != nil {
		return Message{}, err
	}
	if err := tx.Commit(); err != nil {
		return Message{}, err
	}
	return m, nil
}

const msgCols = `m.seq, m.id, m.conversation_id, m.author_kind, m.author_id, m.author_name, m.kind, m.content, m.data, m.created_at`

func (s *MySQLStore) DeleteMessages(ctx context.Context, convID string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	if len(ids) > 500 {
		return 0, inputErr("too many messages at once")
	}
	args := []any{convID}
	for _, id := range ids {
		args = append(args, id)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_messages WHERE conversation_id = ? AND id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return 0, fmt.Errorf("delete messages: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (s *MySQLStore) GetMessage(ctx context.Context, convID, msgID string) (Message, error) {
	msgs, err := s.queryMessages(ctx, `SELECT `+msgCols+` FROM chat_messages m WHERE m.conversation_id = ? AND m.id = ?`, false, convID, msgID)
	if err != nil {
		return Message{}, err
	}
	if len(msgs) == 0 {
		return Message{}, ErrNotFound
	}
	return msgs[0], nil
}

func (s *MySQLStore) ListMessages(ctx context.Context, convID string, q MessageQuery) ([]Message, error) {
	if _, err := s.GetConversation(ctx, convID); err != nil {
		return nil, err
	}
	sqlq := `SELECT ` + msgCols + ` FROM chat_messages m WHERE m.conversation_id = ?`
	args := []any{convID}
	if q.BeforeSeq > 0 {
		sqlq += ` AND m.seq < ?`
		args = append(args, q.BeforeSeq)
	}
	if q.AfterSeq > 0 {
		sqlq += ` AND m.seq > ?`
		args = append(args, q.AfterSeq)
	}
	if !q.IncludeTools {
		sqlq += ` AND m.kind = ?`
		args = append(args, MsgMessage)
	}
	order := `DESC`
	if q.AfterSeq > 0 {
		order = `ASC`
	}
	sqlq += ` ORDER BY m.seq ` + order + ` LIMIT ?`
	args = append(args, clampLimit(q.Limit, 50, 1000))

	msgs, err := s.queryMessages(ctx, sqlq, false, args...)
	if err != nil {
		return nil, err
	}
	if q.AfterSeq == 0 {
		reverse(msgs)
	}
	return msgs, nil
}

func (s *MySQLStore) SearchMessages(ctx context.Context, q SearchQuery) ([]Message, error) {
	sqlq := `SELECT ` + msgCols + `, m.embedding FROM chat_messages m WHERE m.kind = ?`
	args := []any{MsgMessage}
	switch {
	case q.ConversationID != "":
		sqlq += ` AND m.conversation_id = ?`
		args = append(args, q.ConversationID)
	case q.ParticipantID != "":
		sqlq += ` AND m.conversation_id IN (SELECT conversation_id FROM chat_participants WHERE kind = ? AND participant_id = ?)`
		args = append(args, q.ParticipantKind, q.ParticipantID)
	default:
		return nil, inputErr("search needs a conversation_id or a participant")
	}
	if q.BeforeSeq > 0 {
		sqlq += ` AND m.seq < ?`
		args = append(args, q.BeforeSeq)
	}
	sqlq += ` ORDER BY m.seq DESC LIMIT ?`
	args = append(args, s.ScanLimit)

	candidates, err := s.queryMessages(ctx, sqlq, true, args...)
	if err != nil {
		return nil, err
	}
	return rankMessages(s.embedder.Embed(q.Query), candidates, clampLimit(q.Limit, 10, 100)), nil
}

func (s *MySQLStore) queryMessages(ctx context.Context, q string, withVectors bool, args ...any) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query messages: %w", err)
	}
	defer rows.Close()
	dims := len(s.embedder.Embed(""))
	out := []Message{}
	for rows.Next() {
		var (
			m    Message
			data sql.NullString
			vec  []byte
		)
		dest := []any{&m.Seq, &m.ID, &m.ConversationID, &m.AuthorKind, &m.AuthorID, &m.AuthorName, &m.Kind, &m.Content, &data, &m.CreatedAt}
		if withVectors {
			dest = append(dest, &vec)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		if data.Valid && data.String != "" {
			if err := json.Unmarshal([]byte(data.String), &m.Data); err != nil {
				return nil, fmt.Errorf("message %s data: %w", m.ID, err)
			}
		}
		if withVectors {
			if m.Vector = memory.DecodeVector(vec); len(m.Vector) != dims {
				m.Vector = s.embedder.Embed(m.Content)
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- helpers

func isDuplicate(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && me.Number == 1062
}

// alreadyApplied reports duplicate-column / duplicate-key errors from re-running upgrades.
func alreadyApplied(err error) bool {
	var me *mysql.MySQLError
	return errors.As(err, &me) && (me.Number == 1060 || me.Number == 1061)
}

// convIDFits: conversation ids are stored in CHAR(36) columns, so a longer
// one can't name a conversation. Writes check first, because strict MySQL
// answers an over-long value with "data too long" rather than the foreign-key
// error that means "no such conversation".
func convIDFits(id string) bool { return len(id) <= 36 }

func mapFKErr(err error) error {
	var me *mysql.MySQLError
	if errors.As(err, &me) && me.Number == 1452 { // FK violation: no such conversation
		return ErrNotFound
	}
	return err
}

func jsonOrNull[T any](v map[string]T) (sql.NullString, error) {
	if len(v) == 0 {
		return sql.NullString{}, nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return sql.NullString{}, err
	}
	return sql.NullString{String: string(b), Valid: true}, nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// Both stores must implement every Store method.
var (
	_ Store = (*MySQLStore)(nil)
	_ Store = (*MemStore)(nil)
)
