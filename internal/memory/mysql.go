package memory

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"mcpserver/internal/ids"
)

// MySQL stores memory in two InnoDB tables (items + tags). Works with
// MySQL 5.7+/8.x and MariaDB 10.5+.
//
// Vector search: embeddings are stored as float32 BLOBs and scored in Go.
// Each search scans at most ScanLimit of the session's newest matching rows,
// which is fine for per-session memory in the thousands of items. For larger
// corpora, put a vector database (Qdrant, pgvector, etc.) behind the Store
// interface instead.
type MySQL struct {
	db        *sql.DB
	embedder  Embedder
	ScanLimit int
}

type MySQLOptions struct {
	Embedder     Embedder
	ScanLimit    int  // default 5000
	Migrate      bool // create tables if missing
	MaxOpenConns int  // default 10
}

const (
	maxSessionLen = 191 // fits a utf8mb4 index on older MySQL
	maxTagLen     = 191
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS memory_items (
		seq        BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
		id         CHAR(36)        NOT NULL,
		session_id VARCHAR(191)    NOT NULL,
		content    MEDIUMTEXT      NOT NULL,
		metadata   TEXT            NULL,
		embedding  MEDIUMBLOB      NULL,
		created_at DATETIME(6)     NOT NULL,
		PRIMARY KEY (seq),
		UNIQUE KEY uq_memory_items_id (id),
		KEY idx_memory_items_session (session_id, seq)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS memory_tags (
		memory_id CHAR(36)     NOT NULL,
		tag       VARCHAR(191) NOT NULL,
		PRIMARY KEY (memory_id, tag),
		KEY idx_memory_tags_tag (tag),
		CONSTRAINT fk_memory_tags_item FOREIGN KEY (memory_id)
			REFERENCES memory_items (id) ON DELETE CASCADE
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

// NewMySQL opens a connection pool from a go-sql-driver DSN such as
// "user:pass@tcp(localhost:3306)/mcp". parseTime and UTC are forced on.
func NewMySQL(ctx context.Context, dsn string, opts MySQLOptions) (*MySQL, error) {
	cfg, err := mysql.ParseDSN(dsn)
	if err != nil {
		return nil, fmt.Errorf("mysql dsn: %w", err)
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	if cfg.Collation == "" {
		cfg.Collation = "utf8mb4_general_ci"
	}

	db, err := sql.Open("mysql", cfg.FormatDSN())
	if err != nil {
		return nil, err
	}
	maxOpen := opts.MaxOpenConns
	if maxOpen <= 0 {
		maxOpen = 10
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxOpen)
	db.SetConnMaxLifetime(30 * time.Minute)

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, fmt.Errorf("mysql ping: %w", err)
	}

	if opts.Migrate {
		for _, stmt := range schema {
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				db.Close()
				return nil, fmt.Errorf("mysql migrate: %w", err)
			}
		}
	}

	m := &MySQL{db: db, embedder: opts.Embedder, ScanLimit: opts.ScanLimit}
	if m.embedder == nil {
		m.embedder = HashEmbedder{}
	}
	if m.ScanLimit <= 0 {
		m.ScanLimit = 5000
	}
	return m, nil
}

func (m *MySQL) Close() error { return m.db.Close() }

// DB exposes the connection pool so other stores (e.g. chat) can share it.
func (m *MySQL) DB() *sql.DB { return m.db }

func (m *MySQL) AddMemory(ctx context.Context, sessionID string, item Item) (Item, error) {
	if sessionID == "" {
		return Item{}, errors.New("session_id is required")
	}
	if len(sessionID) > maxSessionLen {
		return Item{}, fmt.Errorf("session_id longer than %d bytes", maxSessionLen)
	}
	if strings.TrimSpace(item.Content) == "" {
		return Item{}, errors.New("content is required")
	}
	tags, err := normalizeTags(item.Tags)
	if err != nil {
		return Item{}, err
	}
	if item.ID == "" {
		item.ID = ids.New()
	}
	if item.Timestamp.IsZero() {
		item.Timestamp = time.Now().UTC()
	}
	item.Timestamp = item.Timestamp.UTC().Truncate(time.Microsecond)
	item.SessionID = sessionID
	item.Tags = tags
	item.Score = 0

	var meta sql.NullString
	if len(item.Metadata) > 0 {
		b, err := json.Marshal(item.Metadata)
		if err != nil {
			return Item{}, err
		}
		meta = sql.NullString{String: string(b), Valid: true}
	}

	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return Item{}, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO memory_items (id, session_id, content, metadata, embedding, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		item.ID, sessionID, item.Content, meta, EncodeVector(m.embedder.Embed(item.Content)), item.Timestamp,
	); err != nil {
		return Item{}, fmt.Errorf("insert memory: %w", err)
	}
	for _, tag := range tags {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO memory_tags (memory_id, tag) VALUES (?, ?)`, item.ID, tag,
		); err != nil {
			return Item{}, fmt.Errorf("insert tag: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return Item{}, err
	}
	return public(item), nil
}

func (m *MySQL) Recent(ctx context.Context, sessionID string, limit int) ([]Item, error) {
	return m.Search(ctx, sessionID, "", nil, limit)
}

// DeleteSession removes a session's items; their tags go with them (ON DELETE CASCADE).
func (m *MySQL) DeleteSession(ctx context.Context, sessionID string) (int, error) {
	res, err := m.db.ExecContext(ctx, `DELETE FROM memory_items WHERE session_id = ?`, sessionID)
	if err != nil {
		return 0, fmt.Errorf("delete session: %w", err)
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func (m *MySQL) Search(ctx context.Context, sessionID, query string, tags []string, limit int) ([]Item, error) {
	tags, err := normalizeTags(tags)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(query) == "" {
		if limit <= 0 {
			limit = 20
		}
		items, err := m.load(ctx, sessionID, tags, limit, false)
		if err != nil {
			return nil, err
		}
		if err := m.attachTags(ctx, items); err != nil {
			return nil, err
		}
		return publicAll(items), nil
	}

	if limit <= 0 {
		limit = 10
	}
	candidates, err := m.load(ctx, sessionID, tags, m.ScanLimit, true)
	if err != nil {
		return nil, err
	}
	hits := rank(m.embedder.Embed(query), candidates, limit)
	if err := m.attachTags(ctx, hits); err != nil {
		return nil, err
	}
	return hits, nil
}

// load returns up to limit of the session's newest items carrying all tags.
func (m *MySQL) load(ctx context.Context, sessionID string, tags []string, limit int, withVectors bool) ([]Item, error) {
	cols := "m.id, m.content, m.metadata, m.created_at"
	if withVectors {
		cols += ", m.embedding"
	}
	q := "SELECT " + cols + " FROM memory_items m WHERE m.session_id = ?"
	args := []any{sessionID}
	if len(tags) > 0 {
		q += ` AND (SELECT COUNT(*) FROM memory_tags t
		            WHERE t.memory_id = m.id AND t.tag IN (` + placeholders(len(tags)) + `)) = ?`
		for _, t := range tags {
			args = append(args, t)
		}
		args = append(args, len(tags))
	}
	q += " ORDER BY m.seq DESC LIMIT ?"
	args = append(args, limit)

	rows, err := m.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("query memory: %w", err)
	}
	defer rows.Close()

	dims := -1
	if withVectors {
		dims = len(m.embedder.Embed(""))
	}
	items := []Item{}
	for rows.Next() {
		var (
			it   Item
			meta sql.NullString
			vec  []byte
		)
		dest := []any{&it.ID, &it.Content, &meta, &it.Timestamp}
		if withVectors {
			dest = append(dest, &vec)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		it.SessionID = sessionID
		if meta.Valid && meta.String != "" {
			if err := json.Unmarshal([]byte(meta.String), &it.Metadata); err != nil {
				return nil, fmt.Errorf("memory %s: bad metadata: %w", it.ID, err)
			}
		}
		if withVectors {
			it.Vector = DecodeVector(vec)
			// Re-embed if the stored vector is missing or from a different embedder size.
			if len(it.Vector) != dims {
				it.Vector = m.embedder.Embed(it.Content)
			}
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// attachTags fills Tags for the given items with one query.
func (m *MySQL) attachTags(ctx context.Context, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	idx := make(map[string]int, len(items))
	args := make([]any, len(items))
	for i, it := range items {
		idx[it.ID] = i
		args[i] = it.ID
	}
	rows, err := m.db.QueryContext(ctx,
		`SELECT memory_id, tag FROM memory_tags WHERE memory_id IN (`+placeholders(len(items))+`) ORDER BY memory_id, tag`,
		args...)
	if err != nil {
		return fmt.Errorf("query tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, tag string
		if err := rows.Scan(&id, &tag); err != nil {
			return err
		}
		if i, ok := idx[id]; ok {
			items[i].Tags = append(items[i].Tags, tag)
		}
	}
	return rows.Err()
}

// normalizeTags trims, drops empties and removes case-insensitive duplicates
// (the tag column's collation is case-insensitive, like InMemory matching).
func normalizeTags(tags []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len(t) > maxTagLen {
			return nil, fmt.Errorf("tag longer than %d bytes", maxTagLen)
		}
		k := strings.ToLower(t)
		if !seen[k] {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out, nil
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// EncodeVector packs a vector as little-endian float32s for BLOB storage.
func EncodeVector(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

// DecodeVector is the inverse of EncodeVector; malformed input yields nil.
func DecodeVector(b []byte) []float32 {
	if len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return v
}

func publicAll(items []Item) []Item {
	out := make([]Item, len(items))
	for i, it := range items {
		out[i] = public(it)
	}
	return out
}
