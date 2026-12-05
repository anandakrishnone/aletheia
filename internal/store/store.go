package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

var (
	ErrNotFound  = errors.New("not found")
	ErrAmbiguous = errors.New("ambiguous match")
)

// Person represents an explicitly opted-in contact. Aletheia never indexes
// contacts that do not exist in the persons table.
type Person struct {
	ID                int64    `json:"id"`
	Slug              string   `json:"slug"`
	DisplayName       string   `json:"display_name"`
	Role              string   `json:"role,omitempty"`
	Relationship      string   `json:"relationship,omitempty"`
	ContextNotes      string   `json:"context_notes,omitempty"`
	WAChat            string   `json:"wa_chat,omitempty"`
	Phone             string   `json:"phone,omitempty"`
	CallMatchPatterns []string `json:"call_match_patterns,omitempty"`
	SelfNames         []string `json:"self_names,omitempty"`
	CreatedAt         int64    `json:"created_at"`
	UpdatedAt         int64    `json:"updated_at"`

	// Populated by summary queries
	MessageCount      int `json:"message_count,omitempty"`
	CallCount         int `json:"call_count,omitempty"`
	TranscribedCalls  int `json:"transcribed_calls,omitempty"`
	PendingCalls      int `json:"pending_calls,omitempty"`
	ClaimCount        int `json:"claim_count,omitempty"`
}

// Message represents a single WhatsApp message indexed for an opted-in person.
type Message struct {
	ID            int64  `json:"id"`
	PersonID      int64  `json:"person_id"`
	ExternalID    string `json:"external_id"`
	Source        string `json:"source"`
	ChatJID       string `json:"chat_jid,omitempty"`
	SenderName    string `json:"sender_name"`
	FromMe        bool   `json:"from_me"`
	Timestamp     int64  `json:"timestamp"`
	MsgType       string `json:"msg_type"`
	Body          string `json:"body"`
	MediaCaption  string `json:"media_caption,omitempty"`
	MediaFilename string `json:"media_filename,omitempty"`
	Transcript    string `json:"transcript,omitempty"`
	ReplyToID     string `json:"reply_to_id,omitempty"`
	CreatedAt     int64  `json:"created_at"`
}

// EffectiveText returns the combined searchable display text of a message.
func (m Message) EffectiveText() string {
	var parts []string
	if s := strings.TrimSpace(m.Body); s != "" {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(m.MediaCaption); s != "" && s != strings.TrimSpace(m.Body) {
		parts = append(parts, s)
	}
	if s := strings.TrimSpace(m.Transcript); s != "" {
		parts = append(parts, "[voice note] "+s)
	}
	if len(parts) == 0 && m.MsgType != "" && m.MsgType != "text" {
		if m.MediaFilename != "" {
			return fmt.Sprintf("[%s: %s]", m.MsgType, m.MediaFilename)
		}
		return "[" + m.MsgType + "]"
	}
	return strings.Join(parts, " ")
}

// TranscriptSegment holds an optional speaker-diarized timestamped segment.
type TranscriptSegment struct {
	StartSec float64 `json:"start_sec"`
	EndSec   float64 `json:"end_sec"`
	Speaker  string  `json:"speaker,omitempty"`
	Text     string  `json:"text"`
}

// Call represents a Samsung call recording indexed for an opted-in person.
type Call struct {
	ID                 int64               `json:"id"`
	PersonID           int64               `json:"person_id"`
	CallUID            string              `json:"call_uid"`
	Source             string              `json:"source"`
	DevicePath         string              `json:"device_path,omitempty"`
	LocalPath          string              `json:"local_path,omitempty"`
	Filename           string              `json:"filename"`
	ContactLabel       string              `json:"contact_label"`
	StartedAt          int64               `json:"started_at"`
	DurationSec        float64             `json:"duration_sec"`
	FileSize           int64               `json:"file_size"`
	Codec              string              `json:"codec,omitempty"`
	SHA256             string              `json:"sha256,omitempty"`
	TranscriptStatus   string              `json:"transcript_status"` // pending, transcribed, failed
	TranscriptBackend  string              `json:"transcript_backend,omitempty"`
	TranscriptLanguage string              `json:"transcript_language,omitempty"`
	TranscriptText     string              `json:"transcript_text,omitempty"`
	TranscriptSegments []TranscriptSegment `json:"transcript_segments,omitempty"`
	TranscriptSummary  string              `json:"transcript_summary,omitempty"`
	TranscribedAt      int64               `json:"transcribed_at,omitempty"`
	CreatedAt          int64               `json:"created_at"`
}

// Claim represents a hypothesis or statement tracked for a person.
type Claim struct {
	ID        int64  `json:"id"`
	PersonID  int64  `json:"person_id"`
	ClaimText string `json:"claim_text"`
	Status    string `json:"status"`
	Notes     string `json:"notes,omitempty"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// SearchHit represents a single FTS5 evidence hit across WhatsApp or Calls.
type SearchHit struct {
	PersonID  int64   `json:"person_id"`
	Channel   string  `json:"channel"` // "whatsapp" or "call"
	ItemID    int64   `json:"item_id"`
	Timestamp int64   `json:"timestamp"`
	Speaker   string  `json:"speaker"`
	Snippet   string  `json:"snippet"`
	Rank      float64 `json:"rank"`
	FullText  string  `json:"full_text,omitempty"`
	LocalPath string  `json:"local_path,omitempty"`
	Filename  string  `json:"filename,omitempty"`
	Duration  float64 `json:"duration_sec,omitempty"`
}

type personDirEntry struct {
	person     Person
	nameLower  string
	waLower    string
	phoneDigit string
	patsLower  []string
}

// Store wraps the local SQLite + FTS5 database with prepared context statements
// and an in-memory person directory cache for sub-microsecond contact resolution.
type Store struct {
	db            *sql.DB
	path          string
	stmtCtxBefore *sql.Stmt
	stmtCtxAfter  *sql.Stmt

	dirMu       sync.RWMutex
	dirLoaded   bool
	dirLoadedAt time.Time
	dir         []personDirEntry
	dirByKey    map[string]int // lower(slug|display_name|wa_chat) -> index in dir
}

// Open opens or initializes the SQLite database at dbPath (or ":memory:" for tests).
func Open(dbPath string) (*Store, error) {
	dsn := dbPath
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
		q := url.Values{}
		q.Add("_pragma", "foreign_keys(1)")
		q.Add("_pragma", "journal_mode(WAL)")
		q.Add("_pragma", "busy_timeout(5000)")
		q.Add("_pragma", "synchronous(NORMAL)")
		dsn = "file:" + filepath.ToSlash(dbPath) + "?" + q.Encode()
	} else if dbPath == ":memory:" {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)"
	}

	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	sqlDB.SetMaxOpenConns(1)

	s := &Store{db: sqlDB, path: dbPath}
	if err := s.migrate(context.Background()); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if err := s.prepareStatements(); err != nil {
		_ = sqlDB.Close()
		return nil, err
	}
	if dbPath != ":memory:" && !strings.HasPrefix(dbPath, "file:") {
		_ = os.Chmod(dbPath, 0o600)
	}
	return s, nil
}

func (s *Store) prepareStatements() error {
	var err error
	s.stmtCtxBefore, err = s.db.Prepare(`
		SELECT id, person_id, external_id, source, chat_jid, sender_name, from_me,
		       timestamp, msg_type, body, media_caption, media_filename, transcript, reply_to_id, created_at
		FROM messages
		WHERE person_id = ? AND (timestamp < ? OR (timestamp = ? AND id < ?))
		ORDER BY timestamp DESC, id DESC
		LIMIT ?`)
	if err != nil {
		return err
	}
	s.stmtCtxAfter, err = s.db.Prepare(`
		SELECT id, person_id, external_id, source, chat_jid, sender_name, from_me,
		       timestamp, msg_type, body, media_caption, media_filename, transcript, reply_to_id, created_at
		FROM messages
		WHERE person_id = ? AND (timestamp > ? OR (timestamp = ? AND id > ?))
		ORDER BY timestamp ASC, id ASC
		LIMIT ?`)
	return err
}

// Close closes prepared statements and the underlying SQLite connection.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	if s.stmtCtxBefore != nil {
		_ = s.stmtCtxBefore.Close()
	}
	if s.stmtCtxAfter != nil {
		_ = s.stmtCtxAfter.Close()
	}
	return s.db.Close()
}

// Path returns the configured database path.
func (s *Store) Path() string { return s.path }

func (s *Store) migrate(ctx context.Context) error {
	schema := `
PRAGMA foreign_keys = ON;
PRAGMA temp_store = MEMORY;
PRAGMA cache_size = -16000;

CREATE TABLE IF NOT EXISTS persons (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	slug TEXT NOT NULL UNIQUE,
	display_name TEXT NOT NULL,
	role TEXT NOT NULL DEFAULT '',
	relationship TEXT NOT NULL DEFAULT '',
	context_notes TEXT NOT NULL DEFAULT '',
	wa_chat TEXT NOT NULL DEFAULT '',
	phone TEXT NOT NULL DEFAULT '',
	call_match_json TEXT NOT NULL DEFAULT '[]',
	self_names_json TEXT NOT NULL DEFAULT '[]',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	person_id INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
	external_id TEXT NOT NULL,
	source TEXT NOT NULL,
	chat_jid TEXT NOT NULL DEFAULT '',
	sender_name TEXT NOT NULL DEFAULT '',
	from_me INTEGER NOT NULL DEFAULT 0,
	timestamp INTEGER NOT NULL,
	msg_type TEXT NOT NULL DEFAULT 'text',
	body TEXT NOT NULL DEFAULT '',
	media_caption TEXT NOT NULL DEFAULT '',
	media_filename TEXT NOT NULL DEFAULT '',
	transcript TEXT NOT NULL DEFAULT '',
	reply_to_id TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	UNIQUE(person_id, external_id)
);

CREATE INDEX IF NOT EXISTS idx_messages_person_ts ON messages(person_id, timestamp);
CREATE INDEX IF NOT EXISTS idx_messages_person_from_me ON messages(person_id, from_me, timestamp);

CREATE TABLE IF NOT EXISTS calls (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	person_id INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
	call_uid TEXT NOT NULL,
	source TEXT NOT NULL,
	device_path TEXT NOT NULL DEFAULT '',
	local_path TEXT NOT NULL DEFAULT '',
	filename TEXT NOT NULL,
	contact_label TEXT NOT NULL DEFAULT '',
	started_at INTEGER NOT NULL,
	duration_sec REAL NOT NULL DEFAULT 0,
	file_size INTEGER NOT NULL DEFAULT 0,
	codec TEXT NOT NULL DEFAULT '',
	sha256 TEXT NOT NULL DEFAULT '',
	transcript_status TEXT NOT NULL DEFAULT 'pending',
	transcript_backend TEXT NOT NULL DEFAULT '',
	transcript_language TEXT NOT NULL DEFAULT '',
	transcript_text TEXT NOT NULL DEFAULT '',
	transcript_segments_json TEXT NOT NULL DEFAULT '[]',
	transcript_summary TEXT NOT NULL DEFAULT '',
	transcribed_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	UNIQUE(person_id, call_uid)
);

CREATE INDEX IF NOT EXISTS idx_calls_person_ts ON calls(person_id, started_at);
CREATE INDEX IF NOT EXISTS idx_calls_status ON calls(person_id, transcript_status);

CREATE TABLE IF NOT EXISTS claims (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	person_id INTEGER NOT NULL REFERENCES persons(id) ON DELETE CASCADE,
	claim_text TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'open',
	notes TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_claims_person ON claims(person_id, updated_at DESC);

CREATE VIRTUAL TABLE IF NOT EXISTS evidence_fts USING fts5(
	person_id UNINDEXED,
	channel UNINDEXED,
	item_id UNINDEXED,
	timestamp UNINDEXED,
	speaker UNINDEXED,
	content,
	tokenize='unicode61 remove_diacritics 2'
);

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ai AFTER INSERT ON messages
WHEN trim(COALESCE(NEW.body,'') || ' ' || COALESCE(NEW.media_caption,'') || ' ' || COALESCE(NEW.transcript,'') || ' ' || COALESCE(NEW.media_filename,'')) != ''
BEGIN
	INSERT INTO evidence_fts(rowid, person_id, channel, item_id, timestamp, speaker, content)
	VALUES (
		NEW.id * 2,
		NEW.person_id,
		'whatsapp',
		NEW.id,
		NEW.timestamp,
		CASE WHEN NEW.from_me != 0 THEN 'Me' ELSE COALESCE(NULLIF(NEW.sender_name,''), 'Contact') END,
		trim(COALESCE(NEW.body,'') || ' ' || COALESCE(NEW.media_caption,'') || ' ' || COALESCE(NEW.transcript,'') || ' ' || COALESCE(NEW.media_filename,''))
	);
END;

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_au AFTER UPDATE ON messages
BEGIN
	DELETE FROM evidence_fts WHERE rowid = OLD.id * 2;
	INSERT INTO evidence_fts(rowid, person_id, channel, item_id, timestamp, speaker, content)
	SELECT
		NEW.id * 2,
		NEW.person_id,
		'whatsapp',
		NEW.id,
		NEW.timestamp,
		CASE WHEN NEW.from_me != 0 THEN 'Me' ELSE COALESCE(NULLIF(NEW.sender_name,''), 'Contact') END,
		trim(COALESCE(NEW.body,'') || ' ' || COALESCE(NEW.media_caption,'') || ' ' || COALESCE(NEW.transcript,'') || ' ' || COALESCE(NEW.media_filename,''))
	WHERE trim(COALESCE(NEW.body,'') || ' ' || COALESCE(NEW.media_caption,'') || ' ' || COALESCE(NEW.transcript,'') || ' ' || COALESCE(NEW.media_filename,'')) != '';
END;

CREATE TRIGGER IF NOT EXISTS trg_messages_fts_ad AFTER DELETE ON messages
BEGIN
	DELETE FROM evidence_fts WHERE rowid = OLD.id * 2;
END;

CREATE TRIGGER IF NOT EXISTS trg_calls_fts_ai AFTER INSERT ON calls
WHEN trim(COALESCE(NEW.transcript_text,'') || ' ' || COALESCE(NEW.transcript_summary,'')) != ''
BEGIN
	INSERT INTO evidence_fts(rowid, person_id, channel, item_id, timestamp, speaker, content)
	VALUES (
		NEW.id * 2 + 1,
		NEW.person_id,
		'call',
		NEW.id,
		NEW.started_at,
		COALESCE(NULLIF(NEW.contact_label,''), 'Call'),
		trim(COALESCE(NEW.transcript_text,'') || ' ' || COALESCE(NEW.transcript_summary,''))
	);
END;

CREATE TRIGGER IF NOT EXISTS trg_calls_fts_au AFTER UPDATE ON calls
BEGIN
	DELETE FROM evidence_fts WHERE rowid = OLD.id * 2 + 1;
	INSERT INTO evidence_fts(rowid, person_id, channel, item_id, timestamp, speaker, content)
	SELECT
		NEW.id * 2 + 1,
		NEW.person_id,
		'call',
		NEW.id,
		NEW.started_at,
		COALESCE(NULLIF(NEW.contact_label,''), 'Call'),
		trim(COALESCE(NEW.transcript_text,'') || ' ' || COALESCE(NEW.transcript_summary,''))
	WHERE trim(COALESCE(NEW.transcript_text,'') || ' ' || COALESCE(NEW.transcript_summary,'')) != '';
END;

CREATE TRIGGER IF NOT EXISTS trg_calls_fts_ad AFTER DELETE ON calls
BEGIN
	DELETE FROM evidence_fts WHERE rowid = OLD.id * 2 + 1;
END;
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	return nil
}

// Slugify converts a display name into a clean lowercase slug.
func Slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '-' || r == '_' || r == '.':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "person"
	}
	return out
}

// DigitsOnly extracts only ASCII digits from a phone string.
func DigitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// UpsertPerson adds or updates an explicitly opted-in contact.
func (s *Store) UpsertPerson(ctx context.Context, p Person) (Person, error) {
	p.DisplayName = strings.TrimSpace(p.DisplayName)
	if p.DisplayName == "" {
		return Person{}, fmt.Errorf("display_name is required")
	}
	if strings.TrimSpace(p.Slug) == "" {
		p.Slug = Slugify(p.DisplayName)
	} else {
		p.Slug = Slugify(p.Slug)
	}

	p.CallMatchPatterns = dedupStrings(p.CallMatchPatterns)
	if len(p.CallMatchPatterns) == 0 {
		p.CallMatchPatterns = []string{p.DisplayName}
	}
	p.SelfNames = dedupStrings(p.SelfNames)

	callJSON, _ := json.Marshal(p.CallMatchPatterns)
	selfJSON, _ := json.Marshal(p.SelfNames)
	now := time.Now().Unix()

	existing, err := s.GetPerson(ctx, p.Slug)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `
			UPDATE persons
			SET display_name = ?, role = ?, relationship = ?, context_notes = ?,
			    wa_chat = ?, phone = ?, call_match_json = ?, self_names_json = ?, updated_at = ?
			WHERE id = ?`,
			p.DisplayName, p.Role, p.Relationship, p.ContextNotes,
			p.WAChat, p.Phone, string(callJSON), string(selfJSON), now, existing.ID,
		)
		if err != nil {
			return Person{}, err
		}
		s.invalidateDir()
		return s.GetPerson(ctx, p.Slug)
	}
	if !errors.Is(err, ErrNotFound) {
		return Person{}, err
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO persons (slug, display_name, role, relationship, context_notes, wa_chat, phone, call_match_json, self_names_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.Slug, p.DisplayName, p.Role, p.Relationship, p.ContextNotes,
		p.WAChat, p.Phone, string(callJSON), string(selfJSON), now, now,
	)
	if err != nil {
		return Person{}, err
	}
	p.ID, _ = res.LastInsertId()
	p.CreatedAt = now
	p.UpdatedAt = now
	s.invalidateDir()
	return p, nil
}

// UpdatePersonContext updates only the "who they are" context fields for an opted-in person.
func (s *Store) UpdatePersonContext(ctx context.Context, query, role, relationship, notes string) (Person, error) {
	p, err := s.ResolvePerson(ctx, query)
	if err != nil {
		return Person{}, err
	}
	if strings.TrimSpace(role) != "" {
		p.Role = strings.TrimSpace(role)
	}
	if strings.TrimSpace(relationship) != "" {
		p.Relationship = strings.TrimSpace(relationship)
	}
	if strings.TrimSpace(notes) != "" {
		p.ContextNotes = strings.TrimSpace(notes)
	}
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `
		UPDATE persons SET role = ?, relationship = ?, context_notes = ?, updated_at = ? WHERE id = ?`,
		p.Role, p.Relationship, p.ContextNotes, now, p.ID,
	); err != nil {
		return Person{}, err
	}
	s.invalidateDir()
	return s.GetPerson(ctx, p.Slug)
}

// RemovePerson deletes an opted-in person and all of their indexed messages, calls, claims, and FTS rows.
func (s *Store) RemovePerson(ctx context.Context, query string) (Person, error) {
	p, err := s.ResolvePerson(ctx, query)
	if err != nil {
		return Person{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Person{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE person_id = ?`, p.ID); err != nil {
		return Person{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calls WHERE person_id = ?`, p.ID); err != nil {
		return Person{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM claims WHERE person_id = ?`, p.ID); err != nil {
		return Person{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM persons WHERE id = ?`, p.ID); err != nil {
		return Person{}, err
	}
	if err := tx.Commit(); err != nil {
		return Person{}, err
	}
	s.invalidateDir()
	return p, nil
}

// GetPerson fetches an opted-in person by exact slug.
func (s *Store) GetPerson(ctx context.Context, slug string) (Person, error) {
	row := s.db.QueryRowContext(ctx, personSelectSQL+` WHERE p.slug = ?`, Slugify(slug))
	return scanPerson(row)
}

// GetPersonByID fetches an opted-in person by numeric ID.
func (s *Store) GetPersonByID(ctx context.Context, id int64) (Person, error) {
	row := s.db.QueryRowContext(ctx, personSelectSQL+` WHERE p.id = ?`, id)
	return scanPerson(row)
}

// ListPersons returns all explicitly opted-in people with counts.
func (s *Store) ListPersons(ctx context.Context) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, personSelectSQL+` ORDER BY p.display_name COLLATE NOCASE ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Person
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) invalidateDir() {
	s.dirMu.Lock()
	s.dirLoaded = false
	s.dirMu.Unlock()
}

func (s *Store) reloadDir(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, slug, display_name, role, relationship, context_notes,
		       wa_chat, phone, call_match_json, self_names_json, created_at, updated_at
		FROM persons ORDER BY display_name COLLATE NOCASE ASC`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var entries []personDirEntry
	byKey := make(map[string]int)
	for rows.Next() {
		var p Person
		var callJSON, selfJSON string
		if err := rows.Scan(
			&p.ID, &p.Slug, &p.DisplayName, &p.Role, &p.Relationship, &p.ContextNotes,
			&p.WAChat, &p.Phone, &callJSON, &selfJSON, &p.CreatedAt, &p.UpdatedAt,
		); err != nil {
			return err
		}
		_ = json.Unmarshal([]byte(callJSON), &p.CallMatchPatterns)
		_ = json.Unmarshal([]byte(selfJSON), &p.SelfNames)
		e := personDirEntry{
			person:     p,
			nameLower:  strings.ToLower(p.DisplayName),
			waLower:    strings.ToLower(p.WAChat),
			phoneDigit: DigitsOnly(p.Phone),
		}
		for _, pat := range p.CallMatchPatterns {
			e.patsLower = append(e.patsLower, strings.ToLower(pat))
		}
		idx := len(entries)
		entries = append(entries, e)
		byKey[p.Slug] = idx
		if e.nameLower != "" {
			byKey[e.nameLower] = idx
		}
		if e.waLower != "" {
			byKey[e.waLower] = idx
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	s.dirMu.Lock()
	s.dir = entries
	s.dirByKey = byKey
	s.dirLoaded = true
	s.dirLoadedAt = time.Now()
	s.dirMu.Unlock()
	return nil
}

// ResolvePerson finds an opted-in person by slug, display name, WhatsApp chat, or phone digits
// using the in-memory directory index (refreshing automatically on cache miss or 5s TTL so
// external CLI updates are visible to long-lived MCP servers).
func (s *Store) ResolvePerson(ctx context.Context, query string) (Person, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return Person{}, ErrNotFound
	}
	if p, err := s.resolveFromDir(q, true); err == nil || errors.Is(err, ErrAmbiguous) {
		return p, err
	}
	// Cache miss, stale TTL, or external CLI enrollment: reload directory once and retry.
	if err := s.reloadDir(ctx); err != nil {
		return Person{}, err
	}
	return s.resolveFromDir(q, false)
}

func (s *Store) resolveFromDir(q string, checkTTL bool) (Person, error) {
	s.dirMu.RLock()
	defer s.dirMu.RUnlock()
	if !s.dirLoaded || (checkTTL && time.Since(s.dirLoadedAt) > 5*time.Second) {
		return Person{}, ErrNotFound
	}
	qLower := strings.ToLower(q)
	// 1. O(1) exact lookup by lowercase display name, slug, or wa_chat.
	if idx, ok := s.dirByKey[qLower]; ok {
		return s.dir[idx].person, nil
	}
	qSlug := Slugify(q)
	slugMatchable := qSlug != "person" || strings.Contains(qLower, "person")
	if slugMatchable {
		if idx, ok := s.dirByKey[qSlug]; ok {
			return s.dir[idx].person, nil
		}
	}

	// 2. Phone suffix match (at least 7 digits).
	qDigits := DigitsOnly(q)
	if len(qDigits) >= 7 {
		matchIdx := -1
		matchCount := 0
		for i, e := range s.dir {
			if len(e.phoneDigit) >= 7 && (strings.HasSuffix(e.phoneDigit, qDigits) || strings.HasSuffix(qDigits, e.phoneDigit)) {
				matchIdx = i
				matchCount++
			}
		}
		if matchCount == 1 {
			return s.dir[matchIdx].person, nil
		}
		if matchCount > 1 {
			return Person{}, fmt.Errorf("%w: %q matches multiple opted-in contacts", ErrAmbiguous, q)
		}
	}

	// 3. Partial substring match on display_name, slug, wa_chat, or call match patterns.
	var partial []Person
	for _, e := range s.dir {
		if strings.Contains(e.nameLower, qLower) ||
			(slugMatchable && strings.Contains(e.person.Slug, qSlug)) ||
			(e.waLower != "" && strings.Contains(e.waLower, qLower)) {
			partial = append(partial, e.person)
			continue
		}
		for _, pat := range e.patsLower {
			if strings.Contains(pat, qLower) {
				partial = append(partial, e.person)
				break
			}
		}
	}
	if len(partial) == 1 {
		return partial[0], nil
	}
	if len(partial) > 1 {
		var names []string
		for _, m := range partial {
			names = append(names, fmt.Sprintf("%s (%s)", m.DisplayName, m.Slug))
		}
		return Person{}, fmt.Errorf("%w: %q matches %s", ErrAmbiguous, q, strings.Join(names, ", "))
	}
	return Person{}, fmt.Errorf("%w: contact %q is not opted in", ErrNotFound, q)
}

const personSelectSQL = `
SELECT
	p.id, p.slug, p.display_name, p.role, p.relationship, p.context_notes,
	p.wa_chat, p.phone, p.call_match_json, p.self_names_json, p.created_at, p.updated_at,
	(SELECT COUNT(*) FROM messages m WHERE m.person_id = p.id) AS msg_count,
	(SELECT COUNT(*) FROM calls c WHERE c.person_id = p.id) AS call_count,
	(SELECT COUNT(*) FROM calls c WHERE c.person_id = p.id AND c.transcript_status = 'transcribed') AS transcribed_calls,
	(SELECT COUNT(*) FROM calls c WHERE c.person_id = p.id AND c.transcript_status != 'transcribed') AS pending_calls,
	(SELECT COUNT(*) FROM claims cl WHERE cl.person_id = p.id) AS claim_count
FROM persons p`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanPerson(r rowScanner) (Person, error) {
	var p Person
	var callJSON, selfJSON string
	err := r.Scan(
		&p.ID, &p.Slug, &p.DisplayName, &p.Role, &p.Relationship, &p.ContextNotes,
		&p.WAChat, &p.Phone, &callJSON, &selfJSON, &p.CreatedAt, &p.UpdatedAt,
		&p.MessageCount, &p.CallCount, &p.TranscribedCalls, &p.PendingCalls, &p.ClaimCount,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Person{}, ErrNotFound
	}
	if err != nil {
		return Person{}, err
	}
	_ = json.Unmarshal([]byte(callJSON), &p.CallMatchPatterns)
	_ = json.Unmarshal([]byte(selfJSON), &p.SelfNames)
	return p, nil
}

// UpsertMessages inserts or updates a batch of WhatsApp messages for an opted-in person.
// Returns (insertedOrUpdatedCount, skippedCount, error).
func (s *Store) UpsertMessages(ctx context.Context, personID int64, msgs []Message) (int, error) {
	if len(msgs) == 0 {
		return 0, nil
	}
	// Verify opt-in person exists before writing anything.
	if _, err := s.GetPersonByID(ctx, personID); err != nil {
		return 0, fmt.Errorf("cannot index messages for non-opted-in person %d: %w", personID, err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO messages (
			person_id, external_id, source, chat_jid, sender_name, from_me,
			timestamp, msg_type, body, media_caption, media_filename, transcript, reply_to_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(person_id, external_id) DO UPDATE SET
			sender_name = CASE WHEN excluded.sender_name != '' THEN excluded.sender_name ELSE messages.sender_name END,
			body = CASE WHEN excluded.body != '' THEN excluded.body ELSE messages.body END,
			media_caption = CASE WHEN excluded.media_caption != '' THEN excluded.media_caption ELSE messages.media_caption END,
			media_filename = CASE WHEN excluded.media_filename != '' THEN excluded.media_filename ELSE messages.media_filename END,
			transcript = CASE WHEN excluded.transcript != '' THEN excluded.transcript ELSE messages.transcript END
	`)
	if err != nil {
		return 0, err
	}
	defer stmt.Close()

	now := time.Now().Unix()
	count := 0
	for _, m := range msgs {
		if strings.TrimSpace(m.ExternalID) == "" {
			continue
		}
		fromMe := 0
		if m.FromMe {
			fromMe = 1
		}
		msgType := m.MsgType
		if msgType == "" {
			msgType = "text"
		}
		if _, err := stmt.ExecContext(ctx,
			personID, m.ExternalID, m.Source, m.ChatJID, m.SenderName, fromMe,
			m.Timestamp, msgType, m.Body, m.MediaCaption, m.MediaFilename, m.Transcript, m.ReplyToID, now,
		); err != nil {
			return count, err
		}
		count++
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return count, nil
}

// ListMessages retrieves messages for an opted-in person ordered chronologically.
func (s *Store) ListMessages(ctx context.Context, personID int64, afterTS, beforeTS int64, limit, offset int) ([]Message, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "timestamp >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "timestamp <= ?")
		args = append(args, beforeTS)
	}
	q := `SELECT id, person_id, external_id, source, chat_jid, sender_name, from_me, timestamp, msg_type, body, media_caption, media_filename, transcript, reply_to_id, created_at
		FROM messages WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY timestamp ASC, id ASC`
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
		if offset > 0 {
			q += fmt.Sprintf(" OFFSET %d", offset)
		}
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Message
	for rows.Next() {
		var m Message
		var fromMe int
		if err := rows.Scan(
			&m.ID, &m.PersonID, &m.ExternalID, &m.Source, &m.ChatJID, &m.SenderName, &fromMe,
			&m.Timestamp, &m.MsgType, &m.Body, &m.MediaCaption, &m.MediaFilename, &m.Transcript, &m.ReplyToID, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.FromMe = fromMe != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// CountMessages returns the total indexed WhatsApp message count for a person without scanning payloads.
func (s *Store) CountMessages(ctx context.Context, personID int64) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE person_id = ?`, personID).Scan(&n)
	return n, err
}

// CountMessagesWindow returns indexed WhatsApp message count for a person within an optional time window.
func (s *Store) CountMessagesWindow(ctx context.Context, personID, afterTS, beforeTS int64) (int, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "timestamp >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "timestamp <= ?")
		args = append(args, beforeTS)
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM messages WHERE `+strings.Join(conds, " AND "), args...).Scan(&n)
	return n, err
}

// ListMessagesOrdered fetches at most limit messages in ASC or DESC timestamp order.
func (s *Store) ListMessagesOrdered(ctx context.Context, personID, afterTS, beforeTS int64, limit int, newestFirst bool) ([]Message, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "timestamp >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "timestamp <= ?")
		args = append(args, beforeTS)
	}
	order := "ORDER BY timestamp ASC, id ASC"
	if newestFirst {
		order = "ORDER BY timestamp DESC, id DESC"
	}
	q := `SELECT id, person_id, external_id, source, chat_jid, sender_name, from_me, timestamp, msg_type, body, media_caption, media_filename, transcript, reply_to_id, created_at
		FROM messages WHERE ` + strings.Join(conds, " AND ") + " " + order
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Message, 0, minIntStore(limit, 128))
	for rows.Next() {
		var m Message
		var fromMe int
		if err := rows.Scan(
			&m.ID, &m.PersonID, &m.ExternalID, &m.Source, &m.ChatJID, &m.SenderName, &fromMe,
			&m.Timestamp, &m.MsgType, &m.Body, &m.MediaCaption, &m.MediaFilename, &m.Transcript, &m.ReplyToID, &m.CreatedAt,
		); err != nil {
			return nil, err
		}
		m.FromMe = fromMe != 0
		out = append(out, m)
	}
	return out, rows.Err()
}

// ListCallsOrdered fetches at most limit calls in ASC or DESC start-time order without decoding JSON segments.
func (s *Store) ListCallsOrdered(ctx context.Context, personID, afterTS, beforeTS int64, limit int, newestFirst bool) ([]Call, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "started_at >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "started_at <= ?")
		args = append(args, beforeTS)
	}
	order := "ORDER BY started_at ASC, id ASC"
	if newestFirst {
		order = "ORDER BY started_at DESC, id DESC"
	}
	q := `SELECT id, person_id, local_path, filename, contact_label, started_at, duration_sec,
		       transcript_status, transcript_text, transcript_summary
		FROM calls WHERE ` + strings.Join(conds, " AND ") + " " + order
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Call, 0, minIntStore(limit, 64))
	for rows.Next() {
		var c Call
		if err := rows.Scan(
			&c.ID, &c.PersonID, &c.LocalPath, &c.Filename, &c.ContactLabel, &c.StartedAt, &c.DurationSec,
			&c.TranscriptStatus, &c.TranscriptText, &c.TranscriptSummary,
		); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// MsgStatsRow is a lightweight projection for ComputePersonStats.
type MsgStatsRow struct {
	FromMe        bool
	Timestamp     int64
	MsgType       string
	Body          string
	MediaCaption  string
	MediaFilename string
	Transcript    string
}

// CallStatsRow is a lightweight projection for ComputePersonStats (skips JSON segment decoding).
type CallStatsRow struct {
	StartedAt        int64
	DurationSec      float64
	TranscriptStatus string
	TranscriptText   string
}

// ListStatsInputs loads only the minimal columns required for deterministic stats computation.
func (s *Store) ListStatsInputs(ctx context.Context, personID, afterTS, beforeTS int64) ([]MsgStatsRow, []CallStatsRow, error) {
	var mConds []string
	var mArgs []any
	mConds = append(mConds, "person_id = ?")
	mArgs = append(mArgs, personID)
	if afterTS > 0 {
		mConds = append(mConds, "timestamp >= ?")
		mArgs = append(mArgs, afterTS)
	}
	if beforeTS > 0 {
		mConds = append(mConds, "timestamp <= ?")
		mArgs = append(mArgs, beforeTS)
	}
	mRows, err := s.db.QueryContext(ctx, `
		SELECT from_me, timestamp, msg_type, body, media_caption, media_filename, transcript
		FROM messages WHERE `+strings.Join(mConds, " AND ")+` ORDER BY timestamp ASC, id ASC`, mArgs...)
	if err != nil {
		return nil, nil, err
	}
	var msgs []MsgStatsRow
	for mRows.Next() {
		var r MsgStatsRow
		var fromMe int
		if err := mRows.Scan(&fromMe, &r.Timestamp, &r.MsgType, &r.Body, &r.MediaCaption, &r.MediaFilename, &r.Transcript); err != nil {
			_ = mRows.Close()
			return nil, nil, err
		}
		r.FromMe = fromMe != 0
		msgs = append(msgs, r)
	}
	if err := mRows.Err(); err != nil {
		_ = mRows.Close()
		return nil, nil, err
	}
	_ = mRows.Close()

	var cConds []string
	var cArgs []any
	cConds = append(cConds, "person_id = ?")
	cArgs = append(cArgs, personID)
	if afterTS > 0 {
		cConds = append(cConds, "started_at >= ?")
		cArgs = append(cArgs, afterTS)
	}
	if beforeTS > 0 {
		cConds = append(cConds, "started_at <= ?")
		cArgs = append(cArgs, beforeTS)
	}
	cRows, err := s.db.QueryContext(ctx, `
		SELECT started_at, duration_sec, transcript_status, transcript_text
		FROM calls WHERE `+strings.Join(cConds, " AND ")+` ORDER BY started_at ASC, id ASC`, cArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer cRows.Close()
	var calls []CallStatsRow
	for cRows.Next() {
		var c CallStatsRow
		if err := cRows.Scan(&c.StartedAt, &c.DurationSec, &c.TranscriptStatus, &c.TranscriptText); err != nil {
			return nil, nil, err
		}
		calls = append(calls, c)
	}
	return msgs, calls, cRows.Err()
}

func minIntStore(a, b int) int {
	if a <= 0 || b < a {
		return b
	}
	return a
}

// MessageContext fetches up to beforeN messages immediately preceding and afterN messages
// immediately following (ts, msgID) using indexed SQLite range scans.
func (s *Store) MessageContext(ctx context.Context, personID, msgID, ts int64, beforeN, afterN int) (before []Message, after []Message, err error) {
	if beforeN > 0 {
		rows, qErr := s.stmtCtxBefore.QueryContext(ctx, personID, ts, ts, msgID, beforeN)
		if qErr != nil {
			return nil, nil, qErr
		}
		for rows.Next() {
			var m Message
			var fromMe int
			if sErr := rows.Scan(
				&m.ID, &m.PersonID, &m.ExternalID, &m.Source, &m.ChatJID, &m.SenderName, &fromMe,
				&m.Timestamp, &m.MsgType, &m.Body, &m.MediaCaption, &m.MediaFilename, &m.Transcript, &m.ReplyToID, &m.CreatedAt,
			); sErr != nil {
				_ = rows.Close()
				return nil, nil, sErr
			}
			m.FromMe = fromMe != 0
			before = append(before, m)
		}
		_ = rows.Close()
		// Reverse DESC results back into chronological ASC order.
		for i, j := 0, len(before)-1; i < j; i, j = i+1, j-1 {
			before[i], before[j] = before[j], before[i]
		}
	}
	if afterN > 0 {
		rows, qErr := s.stmtCtxAfter.QueryContext(ctx, personID, ts, ts, msgID, afterN)
		if qErr != nil {
			return nil, nil, qErr
		}
		for rows.Next() {
			var m Message
			var fromMe int
			if sErr := rows.Scan(
				&m.ID, &m.PersonID, &m.ExternalID, &m.Source, &m.ChatJID, &m.SenderName, &fromMe,
				&m.Timestamp, &m.MsgType, &m.Body, &m.MediaCaption, &m.MediaFilename, &m.Transcript, &m.ReplyToID, &m.CreatedAt,
			); sErr != nil {
				_ = rows.Close()
				return nil, nil, sErr
			}
			m.FromMe = fromMe != 0
			after = append(after, m)
		}
		_ = rows.Close()
	}
	return before, after, nil
}

// CountCalls returns total indexed calls for a person within an optional time window.
func (s *Store) CountCalls(ctx context.Context, personID, afterTS, beforeTS int64) (int, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "started_at >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "started_at <= ?")
		args = append(args, beforeTS)
	}
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM calls WHERE `+strings.Join(conds, " AND "), args...).Scan(&n)
	return n, err
}

// ListPendingCallMeta returns lightweight metadata for untranscribed calls without loading transcript blobs.
func (s *Store) ListPendingCallMeta(ctx context.Context, personID, afterTS, beforeTS int64) ([]Call, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?", "transcript_status != 'transcribed'")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "started_at >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "started_at <= ?")
		args = append(args, beforeTS)
	}
	q := `SELECT id, filename, started_at, duration_sec, local_path FROM calls WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY started_at ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Call
	for rows.Next() {
		var c Call
		if err := rows.Scan(&c.ID, &c.Filename, &c.StartedAt, &c.DurationSec, &c.LocalPath); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
// UpsertCall inserts or updates a Samsung call recording for an opted-in person without overwriting existing transcripts.
func (s *Store) UpsertCall(ctx context.Context, c Call) (Call, bool, error) {
	if _, err := s.GetPersonByID(ctx, c.PersonID); err != nil {
		return Call{}, false, fmt.Errorf("cannot index call for non-opted-in person %d: %w", c.PersonID, err)
	}
	if c.TranscriptStatus == "" {
		c.TranscriptStatus = "pending"
	}
	segJSON, _ := json.Marshal(c.TranscriptSegments)
	if len(c.TranscriptSegments) == 0 {
		segJSON = []byte("[]")
	}
	now := time.Now().Unix()

	var existingID int64
	err := s.db.QueryRowContext(ctx, `SELECT id FROM calls WHERE person_id = ? AND call_uid = ?`, c.PersonID, c.CallUID).Scan(&existingID)
	inserted := errors.Is(err, sql.ErrNoRows)

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO calls (
			person_id, call_uid, source, device_path, local_path, filename, contact_label,
			started_at, duration_sec, file_size, codec, sha256,
			transcript_status, transcript_backend, transcript_language, transcript_text,
			transcript_segments_json, transcript_summary, transcribed_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(person_id, call_uid) DO UPDATE SET
			device_path = CASE WHEN excluded.device_path != '' THEN excluded.device_path ELSE calls.device_path END,
			local_path = CASE WHEN excluded.local_path != '' THEN excluded.local_path ELSE calls.local_path END,
			duration_sec = CASE WHEN excluded.duration_sec > 0 THEN excluded.duration_sec ELSE calls.duration_sec END,
			file_size = CASE WHEN excluded.file_size > 0 THEN excluded.file_size ELSE calls.file_size END,
			codec = CASE WHEN excluded.codec != '' THEN excluded.codec ELSE calls.codec END,
			sha256 = CASE WHEN excluded.sha256 != '' THEN excluded.sha256 ELSE calls.sha256 END
	`,
		c.PersonID, c.CallUID, c.Source, c.DevicePath, c.LocalPath, c.Filename, c.ContactLabel,
		c.StartedAt, c.DurationSec, c.FileSize, c.Codec, c.SHA256,
		c.TranscriptStatus, c.TranscriptBackend, c.TranscriptLanguage, c.TranscriptText,
		string(segJSON), c.TranscriptSummary, c.TranscribedAt, now,
	)
	if err != nil {
		return Call{}, false, err
	}
	saved, err := s.GetCallByUID(ctx, c.PersonID, c.CallUID)
	return saved, inserted, err
}

// GetCall fetches a call by primary ID.
func (s *Store) GetCall(ctx context.Context, callID int64) (Call, error) {
	row := s.db.QueryRowContext(ctx, callSelectSQL+` WHERE id = ?`, callID)
	return scanCall(row)
}

// GetCallByUID fetches a call by (person_id, call_uid).
func (s *Store) GetCallByUID(ctx context.Context, personID int64, callUID string) (Call, error) {
	row := s.db.QueryRowContext(ctx, callSelectSQL+` WHERE person_id = ? AND call_uid = ?`, personID, callUID)
	return scanCall(row)
}

// ListCalls returns calls for an opted-in person ordered chronologically.
func (s *Store) ListCalls(ctx context.Context, personID int64, afterTS, beforeTS int64, onlyPending bool) ([]Call, error) {
	var conds []string
	var args []any
	conds = append(conds, "person_id = ?")
	args = append(args, personID)
	if afterTS > 0 {
		conds = append(conds, "started_at >= ?")
		args = append(args, afterTS)
	}
	if beforeTS > 0 {
		conds = append(conds, "started_at <= ?")
		args = append(args, beforeTS)
	}
	if onlyPending {
		conds = append(conds, "transcript_status != 'transcribed'")
	}
	q := callSelectSQL + ` WHERE ` + strings.Join(conds, " AND ") + ` ORDER BY started_at ASC, id ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Call
	for rows.Next() {
		c, err := scanCall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// SaveCallTranscript persists a call transcript (from agent-native, gemini, or whisper)
// and triggers automatic FTS5 indexing.
func (s *Store) SaveCallTranscript(ctx context.Context, callID int64, backend, language, text, summary string, segments []TranscriptSegment) (Call, error) {
	if _, err := s.GetCall(ctx, callID); err != nil {
		return Call{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Call{}, fmt.Errorf("transcript text cannot be empty")
	}
	if strings.TrimSpace(backend) == "" {
		backend = "agent-native"
	}
	segJSON := "[]"
	if len(segments) > 0 {
		if b, err := json.Marshal(segments); err == nil {
			segJSON = string(b)
		}
	}
	now := time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `
		UPDATE calls
		SET transcript_status = 'transcribed',
		    transcript_backend = ?,
		    transcript_language = ?,
		    transcript_text = ?,
		    transcript_segments_json = ?,
		    transcript_summary = ?,
		    transcribed_at = ?
		WHERE id = ?`,
		strings.TrimSpace(backend), strings.TrimSpace(language), text, segJSON, strings.TrimSpace(summary), now, callID,
	); err != nil {
		return Call{}, err
	}
	return s.GetCall(ctx, callID)
}

const callSelectSQL = `
SELECT
	id, person_id, call_uid, source, device_path, local_path, filename, contact_label,
	started_at, duration_sec, file_size, codec, sha256,
	transcript_status, transcript_backend, transcript_language, transcript_text,
	transcript_segments_json, transcript_summary, transcribed_at, created_at
FROM calls`

func scanCall(r rowScanner) (Call, error) {
	var c Call
	var segJSON string
	err := r.Scan(
		&c.ID, &c.PersonID, &c.CallUID, &c.Source, &c.DevicePath, &c.LocalPath, &c.Filename, &c.ContactLabel,
		&c.StartedAt, &c.DurationSec, &c.FileSize, &c.Codec, &c.SHA256,
		&c.TranscriptStatus, &c.TranscriptBackend, &c.TranscriptLanguage, &c.TranscriptText,
		&segJSON, &c.TranscriptSummary, &c.TranscribedAt, &c.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Call{}, ErrNotFound
	}
	if err != nil {
		return Call{}, err
	}
	_ = json.Unmarshal([]byte(segJSON), &c.TranscriptSegments)
	return c, nil
}

// SaveClaim adds a hypothesis/claim tracked for an opted-in person.
func (s *Store) SaveClaim(ctx context.Context, personID int64, claimText, status, notes string) (Claim, error) {
	claimText = strings.TrimSpace(claimText)
	if claimText == "" {
		return Claim{}, fmt.Errorf("claim_text is required")
	}
	if status == "" {
		status = "open"
	}
	now := time.Now().Unix()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO claims (person_id, claim_text, status, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		personID, claimText, status, strings.TrimSpace(notes), now, now,
	)
	if err != nil {
		return Claim{}, err
	}
	id, _ := res.LastInsertId()
	return Claim{
		ID:        id,
		PersonID:  personID,
		ClaimText: claimText,
		Status:    status,
		Notes:     strings.TrimSpace(notes),
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

// UpdateClaim updates an existing claim's status and notes for an opted-in person.
func (s *Store) UpdateClaim(ctx context.Context, personID, claimID int64, status, notes string) (Claim, error) {
	status = strings.ToLower(strings.TrimSpace(status))
	switch status {
	case "", "open", "supported", "contradicted", "mixed", "insufficient":
	default:
		return Claim{}, fmt.Errorf("invalid claim_status %q (expected open, supported, contradicted, mixed, or insufficient)", status)
	}
	var cl Claim
	err := s.db.QueryRowContext(ctx, `
		SELECT id, person_id, claim_text, status, notes, created_at, updated_at
		FROM claims WHERE id = ? AND person_id = ?`, claimID, personID,
	).Scan(&cl.ID, &cl.PersonID, &cl.ClaimText, &cl.Status, &cl.Notes, &cl.CreatedAt, &cl.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Claim{}, fmt.Errorf("%w: claim %d not found for person", ErrNotFound, claimID)
	}
	if err != nil {
		return Claim{}, err
	}
	if status != "" {
		cl.Status = status
	}
	if strings.TrimSpace(notes) != "" {
		cl.Notes = strings.TrimSpace(notes)
	}
	cl.UpdatedAt = time.Now().Unix()
	if _, err := s.db.ExecContext(ctx, `UPDATE claims SET status = ?, notes = ?, updated_at = ? WHERE id = ?`,
		cl.Status, cl.Notes, cl.UpdatedAt, cl.ID); err != nil {
		return Claim{}, err
	}
	return cl, nil
}

// ListClaims returns claims stored for an opted-in person.
func (s *Store) ListClaims(ctx context.Context, personID int64) ([]Claim, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, person_id, claim_text, status, notes, created_at, updated_at
		FROM claims WHERE person_id = ? ORDER BY updated_at DESC, id DESC`, personID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Claim
	for rows.Next() {
		var cl Claim
		if err := rows.Scan(&cl.ID, &cl.PersonID, &cl.ClaimText, &cl.Status, &cl.Notes, &cl.CreatedAt, &cl.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, cl)
	}
	return out, rows.Err()
}

// SearchOptions configures FTS5 evidence search.
type SearchOptions struct {
	PersonID int64
	Query    string
	Channel  string // "", "all", "whatsapp", "call"
	AfterTS  int64
	BeforeTS int64
	MatchAny bool // true => OR tokens (good for broad claim retrieval)
	Limit    int
}

// SearchEvidence runs a unified FTS5 BM25 search across WhatsApp messages and transcribed calls.
func (s *Store) SearchEvidence(ctx context.Context, opt SearchOptions) ([]SearchHit, error) {
	ftsQuery := BuildFTSQuery(opt.Query, opt.MatchAny)
	if ftsQuery == "" {
		return nil, nil
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 200 {
		limit = 200
	}

	var conds []string
	var args []any
	conds = append(conds, "evidence_fts MATCH ?")
	args = append(args, ftsQuery)
	if opt.PersonID > 0 {
		conds = append(conds, "CAST(person_id AS INTEGER) = ?")
		args = append(args, opt.PersonID)
	}
	ch := strings.ToLower(strings.TrimSpace(opt.Channel))
	if ch == "whatsapp" || ch == "call" {
		conds = append(conds, "channel = ?")
		args = append(args, ch)
	}
	if opt.AfterTS > 0 {
		conds = append(conds, "CAST(timestamp AS INTEGER) >= ?")
		args = append(args, opt.AfterTS)
	}
	if opt.BeforeTS > 0 {
		conds = append(conds, "CAST(timestamp AS INTEGER) <= ?")
		args = append(args, opt.BeforeTS)
	}

	q := `
		SELECT
			CAST(person_id AS INTEGER),
			channel,
			CAST(item_id AS INTEGER),
			CAST(timestamp AS INTEGER),
			speaker,
			snippet(evidence_fts, 5, '«', '»', '…', 20),
			content,
			bm25(evidence_fts)
		FROM evidence_fts
		WHERE ` + strings.Join(conds, " AND ") + `
		ORDER BY bm25(evidence_fts) ASC, CAST(timestamp AS INTEGER) DESC
		LIMIT ?`
	args = append(args, limit)

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("fts5 search %q: %w", ftsQuery, err)
	}
	defer rows.Close()

	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.PersonID, &h.Channel, &h.ItemID, &h.Timestamp, &h.Speaker, &h.Snippet, &h.FullText, &h.Rank); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Hydrate call metadata in one batched query when call hits are present.
	var callIDs []any
	callIdx := make(map[int64][]int)
	for i := range hits {
		if hits[i].Channel == "call" {
			if _, seen := callIdx[hits[i].ItemID]; !seen {
				callIDs = append(callIDs, hits[i].ItemID)
			}
			callIdx[hits[i].ItemID] = append(callIdx[hits[i].ItemID], i)
		}
	}
	if len(callIDs) > 0 {
		ph := strings.TrimRight(strings.Repeat("?,", len(callIDs)), ",")
		cRows, err := s.db.QueryContext(ctx, `SELECT id, local_path, filename, duration_sec FROM calls WHERE id IN (`+ph+`)`, callIDs...)
		if err == nil {
			for cRows.Next() {
				var id int64
				var lp, fn string
				var dur float64
				if cRows.Scan(&id, &lp, &fn, &dur) == nil {
					for _, idx := range callIdx[id] {
						hits[idx].LocalPath = lp
						hits[idx].Filename = fn
						hits[idx].Duration = dur
					}
				}
			}
			_ = cRows.Close()
		}
	}
	return hits, nil
}

// BuildFTSQuery safely converts user input into a valid FTS5 MATCH expression.
func BuildFTSQuery(raw string, matchAny bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	tokens := TokenizeQuery(raw)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		escaped := strings.ReplaceAll(tok, `"`, `""`)
		if len([]rune(escaped)) >= 3 {
			parts = append(parts, `"`+escaped+`"*`)
		} else {
			parts = append(parts, `"`+escaped+`"`)
		}
	}
	sep := " AND "
	if matchAny {
		sep = " OR "
	}
	return strings.Join(parts, sep)
}

// TokenizeQuery splits text into clean lowercase Unicode word/number tokens.
func TokenizeQuery(raw string) []string {
	var tokens []string
	var cur strings.Builder
	seen := make(map[string]bool)
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		t := strings.ToLower(cur.String())
		cur.Reset()
		if len([]rune(t)) < 2 {
			return
		}
		if !seen[t] {
			seen[t] = true
			tokens = append(tokens, t)
		}
	}
	for _, r := range raw {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return tokens
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		k := strings.ToLower(s)
		if !seen[k] {
			seen[k] = true
			out = append(out, s)
		}
	}
	return out
}
