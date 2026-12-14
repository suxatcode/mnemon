package store

import (
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/suxatcode/mnemon/internal/embed"
	_ "modernc.org/sqlite"
)

// DefaultStoreName is the fallback store when none is specified.
const DefaultStoreName = "default"

const embeddingFloat32UserVersion = 1

var validStoreNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// dbExecer abstracts sql.DB and sql.Tx so store methods work in both contexts.
type dbExecer interface {
	Exec(string, ...any) (sql.Result, error)
	Query(string, ...any) (*sql.Rows, error)
	QueryRow(string, ...any) *sql.Row
}

type reboundExecer struct {
	inner   dbExecer
	dialect Dialect
}

func (r reboundExecer) Exec(query string, args ...any) (sql.Result, error) {
	return r.inner.Exec(rebind(r.dialect, query), args...)
}

func (r reboundExecer) Query(query string, args ...any) (*sql.Rows, error) {
	return r.inner.Query(rebind(r.dialect, query), args...)
}

func (r reboundExecer) QueryRow(query string, args ...any) *sql.Row {
	return r.inner.QueryRow(rebind(r.dialect, query), args...)
}

// Options controls how a store is opened.
type Options struct {
	DataDir     string
	DatabaseURL string
	ReadOnly    bool
}

// DB wraps a SQLite or Postgres database connection.
type DB struct {
	conn     *sql.DB
	tx       *sql.Tx // current active transaction (nil = no transaction)
	path     string
	readOnly bool
	dialect  Dialect
}

// Dialect returns the SQL dialect of this connection.
func (db *DB) Dialect() Dialect { return db.dialect }

// Ping verifies the database is reachable.
func (db *DB) Ping() error {
	if db.conn == nil {
		return fmt.Errorf("database is not open")
	}
	return db.conn.Ping()
}

// IsReadOnly returns true if the database was opened in read-only mode.
func (db *DB) IsReadOnly() bool { return db.readOnly }

// execer returns the active transaction if set, otherwise the raw connection.
func (db *DB) execer() dbExecer {
	var inner dbExecer = db.conn
	if db.tx != nil {
		inner = db.tx
	}
	return reboundExecer{inner: inner, dialect: db.dialect}
}

// InTransaction runs fn inside a single SQL transaction.
// fn receives a scoped *DB whose tx pointer is private to this call, so
// concurrent InTransaction calls on the same *DB do not share db.tx.
// Store methods used inside fn must go through the scoped *DB, not the receiver.
func (db *DB) InTransaction(fn func(*DB) error) error {
	if db.tx != nil {
		return fmt.Errorf("nested transactions not supported")
	}
	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	scoped := *db
	scoped.tx = tx
	if err := fn(&scoped); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// DefaultDataDir returns ~/.mnemon.
func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = os.Getenv("HOME")
	}
	if home == "" {
		home = "/tmp"
	}
	return filepath.Join(home, ".mnemon")
}

// ValidStoreName returns true if name matches [a-zA-Z0-9][a-zA-Z0-9_-]*.
func ValidStoreName(name string) bool {
	return validStoreNameRe.MatchString(name)
}

// StoreDir returns <baseDir>/data/<name>.
func StoreDir(baseDir, name string) string {
	return filepath.Join(baseDir, "data", name)
}

// ActiveFile returns the path to <baseDir>/active.
func ActiveFile(baseDir string) string {
	return filepath.Join(baseDir, "active")
}

// ReadActive reads the active store name from <baseDir>/active.
// Returns DefaultStoreName if the file doesn't exist or is empty.
func ReadActive(baseDir string) string {
	data, err := os.ReadFile(ActiveFile(baseDir))
	if err != nil {
		return DefaultStoreName
	}
	name := strings.TrimSpace(string(data))
	if name == "" {
		return DefaultStoreName
	}
	if !ValidStoreName(name) {
		return DefaultStoreName
	}
	return name
}

// WriteActive writes the active store name to <baseDir>/active.
func WriteActive(baseDir, name string) error {
	if !ValidStoreName(name) {
		return fmt.Errorf("invalid store name %q", name)
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(ActiveFile(baseDir), []byte(name+"\n"), 0o644)
}

// ListStores returns sorted names of all stores under <baseDir>/data/.
func ListStores(baseDir string) ([]string, error) {
	dataDir := filepath.Join(baseDir, "data")
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() && ValidStoreName(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// StoreExists checks whether the named store directory exists.
func StoreExists(baseDir, name string) bool {
	if !ValidStoreName(name) {
		return false
	}
	fi, err := os.Stat(StoreDir(baseDir, name))
	return err == nil && fi.IsDir()
}

// MigrateIfNeeded moves a legacy ~/.mnemon/mnemon.db into the new
// data/default/ layout. It is safe to call multiple times.
func MigrateIfNeeded(baseDir string) error {
	oldDB := filepath.Join(baseDir, "mnemon.db")
	newDir := StoreDir(baseDir, DefaultStoreName)
	newDB := filepath.Join(newDir, "mnemon.db")

	// Also check for WAL/SHM files
	oldWAL := oldDB + "-wal"
	oldSHM := oldDB + "-shm"

	// Already migrated or fresh install
	if _, err := os.Stat(oldDB); os.IsNotExist(err) {
		return nil
	}
	// If new layout already exists, don't overwrite
	if _, err := os.Stat(newDB); err == nil {
		return nil
	}

	if err := os.MkdirAll(newDir, 0o755); err != nil {
		return fmt.Errorf("create default store dir: %w", err)
	}
	if err := os.Rename(oldDB, newDB); err != nil {
		return fmt.Errorf("migrate database: %w", err)
	}

	// Move WAL and SHM if they exist
	if err := renameIfExists(oldWAL, newDB+"-wal"); err != nil {
		return fmt.Errorf("migrate WAL: %w", err)
	}
	if err := renameIfExists(oldSHM, newDB+"-shm"); err != nil {
		return fmt.Errorf("migrate SHM: %w", err)
	}

	fmt.Fprintf(os.Stderr, "mnemon: migrated database to %s\n", newDB)
	return nil
}

func renameIfExists(oldPath, newPath string) error {
	if _, err := os.Stat(oldPath); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Rename(oldPath, newPath)
}

// OpenReadOnly opens the SQLite database in read-only mode.
// Safe for read-only filesystem mounts: uses journal_mode=OFF to avoid
// writing WAL/SHM sidecar files.
func OpenReadOnly(dataDir string) (*DB, error) {
	return OpenWithOptions(Options{DataDir: dataDir, ReadOnly: true})
}

// Open opens (or creates) the SQLite database at the given directory.
func Open(dataDir string) (*DB, error) {
	return OpenWithOptions(Options{DataDir: dataDir})
}

// OpenWithOptions opens SQLite (default) or Postgres from a connection URL.
func OpenWithOptions(opts Options) (*DB, error) {
	dsn := strings.TrimSpace(opts.DatabaseURL)
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("MNEMON_DATABASE_URL"))
	}
	if isPostgresURL(dsn) {
		if opts.ReadOnly {
			return nil, fmt.Errorf("read-only postgres is not supported")
		}
		return openPostgres(dsn)
	}
	if strings.HasPrefix(dsn, "sqlite:") {
		opts.DataDir = strings.TrimPrefix(dsn, "sqlite:")
	}
	if opts.ReadOnly {
		return openSQLiteReadOnly(opts.DataDir)
	}
	return openSQLite(opts.DataDir)
}

func isPostgresURL(dsn string) bool {
	return strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
}

func openSQLiteReadOnly(dataDir string) (*DB, error) {
	dbPath := filepath.Join(dataDir, "mnemon.db")
	if _, err := os.Stat(dbPath); err != nil {
		return nil, fmt.Errorf("database not found: %s", dbPath)
	}
	conn, err := sql.Open("sqlite", dbPath+"?mode=ro&_pragma=journal_mode(OFF)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("open readonly database: %w", err)
	}
	conn.SetMaxOpenConns(1)
	return &DB{conn: conn, path: dbPath, readOnly: true, dialect: DialectSQLite}, nil
}

func openSQLite(dataDir string) (*DB, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "mnemon.db")
	conn, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	conn.SetMaxOpenConns(1)
	db := &DB{conn: conn, path: dbPath, dialect: DialectSQLite}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

func openPostgres(dsn string) (*DB, error) {
	if _, err := url.Parse(dsn); err != nil {
		return nil, fmt.Errorf("parse postgres url: %w", err)
	}
	conn, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, fmt.Errorf("open postgres: %w", err)
	}
	conn.SetMaxOpenConns(20)
	conn.SetMaxIdleConns(5)
	conn.SetConnMaxLifetime(30 * time.Minute)
	if err := conn.Ping(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	db := &DB{conn: conn, path: dsn, dialect: DialectPostgres}
	if err := db.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return db, nil
}

// Close closes the database connection.
func (db *DB) Close() error {
	return db.conn.Close()
}

// Path returns the database file path.
func (db *DB) Path() string {
	return db.path
}

// DisplayPath is safe to show to clients. Postgres DSNs have the password redacted.
func (db *DB) DisplayPath() string {
	if db.dialect != DialectPostgres {
		return db.path
	}
	u, err := url.Parse(db.path)
	if err != nil {
		return "postgres://"
	}
	return u.Redacted()
}

// Conn returns the underlying sql.DB for advanced queries.
func (db *DB) Conn() *sql.DB {
	return db.conn
}

func (db *DB) migrate() error {
	schema := db.baseSchema()
	if _, err := db.conn.Exec(schema); err != nil {
		return err
	}

	if err := db.addColumn("insights", "last_accessed_at", "TEXT"); err != nil {
		return fmt.Errorf("add last_accessed_at: %w", err)
	}
	if err := db.addColumn("insights", "embedding", db.dialect.blobType()); err != nil {
		return fmt.Errorf("add embedding: %w", err)
	}
	if db.dialect == DialectSQLite {
		if err := db.migrateEmbeddingsToFloat32(); err != nil {
			return fmt.Errorf("migrate embeddings to float32: %w", err)
		}
	}
	if err := db.addColumn("insights", "effective_importance", "REAL DEFAULT 0.5"); err != nil {
		return fmt.Errorf("add effective_importance: %w", err)
	}
	if err := db.addColumn("insights", "owner_principal", "TEXT NOT NULL DEFAULT 'local'"); err != nil {
		return fmt.Errorf("add owner_principal: %w", err)
	}
	if err := db.addColumn("insights", "layer", "TEXT NOT NULL DEFAULT 'personal'"); err != nil {
		return fmt.Errorf("add layer: %w", err)
	}
	if err := db.addColumn("insights", "external_ref", "TEXT"); err != nil {
		return fmt.Errorf("add external_ref: %w", err)
	}
	if err := db.addColumn("insights", "source_uri", "TEXT"); err != nil {
		return fmt.Errorf("add source_uri: %w", err)
	}
	if _, err := db.conn.Exec(`CREATE INDEX IF NOT EXISTS idx_insights_effective_imp ON insights(effective_importance)`); err != nil {
		return fmt.Errorf("create effective_imp index: %w", err)
	}
	if _, err := db.conn.Exec(`CREATE INDEX IF NOT EXISTS idx_prune_candidates ON insights(deleted_at, importance, access_count, effective_importance)`); err != nil {
		return fmt.Errorf("create prune_candidates index: %w", err)
	}
	if _, err := db.conn.Exec(`CREATE INDEX IF NOT EXISTS idx_insights_owner_layer ON insights(owner_principal, layer)`); err != nil {
		return fmt.Errorf("create owner_layer index: %w", err)
	}
	if _, err := db.conn.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_insights_external_ref ON insights(external_ref) WHERE external_ref IS NOT NULL AND external_ref != ''`); err != nil {
		return fmt.Errorf("create external_ref index: %w", err)
	}

	if db.dialect == DialectSQLite {
		if err := db.migrateRemoveNarrativeEdges(); err != nil {
			return fmt.Errorf("remove narrative edges: %w", err)
		}
	}

	var narrativeCount int
	_ = db.conn.QueryRow(`SELECT COUNT(*) FROM insights WHERE category = 'narrative' AND deleted_at IS NULL`).Scan(&narrativeCount)
	if narrativeCount > 0 {
		now := time.Now().UTC().Format(time.RFC3339)
		if _, err := db.execer().Exec(`UPDATE insights SET deleted_at = ? WHERE category = 'narrative' AND deleted_at IS NULL`, now); err != nil {
			return fmt.Errorf("clean narrative insights: %w", err)
		}
	}
	return nil
}

func (db *DB) baseSchema() string {
	oplogID := "INTEGER PRIMARY KEY AUTOINCREMENT"
	if db.dialect == DialectPostgres {
		oplogID = "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY"
	}
	return fmt.Sprintf(`
CREATE TABLE IF NOT EXISTS insights (
    id          TEXT PRIMARY KEY,
    content     TEXT NOT NULL,
    category    TEXT DEFAULT 'general',
    importance  INTEGER DEFAULT 3,
    tags        TEXT DEFAULT '[]',
    entities    TEXT DEFAULT '[]',
    source      TEXT DEFAULT 'user',
    access_count INTEGER DEFAULT 0,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    deleted_at  TEXT
);

CREATE TABLE IF NOT EXISTS edges (
    source_id   TEXT NOT NULL,
    target_id   TEXT NOT NULL,
    edge_type   TEXT NOT NULL CHECK(edge_type IN ('temporal','semantic','causal','entity')),
    weight      REAL DEFAULT 1.0,
    metadata    TEXT DEFAULT '{}',
    created_at  TEXT NOT NULL,
    PRIMARY KEY (source_id, target_id, edge_type),
    FOREIGN KEY (source_id) REFERENCES insights(id) ON DELETE CASCADE,
    FOREIGN KEY (target_id) REFERENCES insights(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_insights_category ON insights(category);
CREATE INDEX IF NOT EXISTS idx_insights_importance ON insights(importance);
CREATE INDEX IF NOT EXISTS idx_insights_created ON insights(created_at);
CREATE INDEX IF NOT EXISTS idx_insights_deleted ON insights(deleted_at);
CREATE INDEX IF NOT EXISTS idx_insights_source ON insights(source);
CREATE INDEX IF NOT EXISTS idx_edges_source ON edges(source_id);
CREATE INDEX IF NOT EXISTS idx_edges_target ON edges(target_id);
CREATE INDEX IF NOT EXISTS idx_edges_type ON edges(edge_type);
CREATE INDEX IF NOT EXISTS idx_edges_source_type ON edges(source_id, edge_type);
CREATE INDEX IF NOT EXISTS idx_edges_target_type ON edges(target_id, edge_type);

CREATE TABLE IF NOT EXISTS oplog (
    id          %s,
    operation   TEXT NOT NULL,
    insight_id  TEXT,
    detail      TEXT DEFAULT '',
    created_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oplog_created ON oplog(created_at);

CREATE TABLE IF NOT EXISTS principals (
    principal  TEXT PRIMARY KEY,
    role       TEXT NOT NULL CHECK(role IN ('user','org')),
    disabled   INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS issued_tokens (
    jti        TEXT PRIMARY KEY,
    principal  TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked    INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    FOREIGN KEY (principal) REFERENCES principals(principal)
);
CREATE INDEX IF NOT EXISTS idx_issued_tokens_principal ON issued_tokens(principal);

CREATE TABLE IF NOT EXISTS credentials (
    principal     TEXT PRIMARY KEY REFERENCES principals(principal),
    password_hash TEXT NOT NULL,
    created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_codes (
    code_hash      TEXT PRIMARY KEY,
    principal      TEXT NOT NULL,
    client_id      TEXT NOT NULL,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    expires_at     TEXT NOT NULL,
    created_at     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS refresh_tokens (
    token_hash TEXT PRIMARY KEY,
    principal  TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    revoked    INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS browser_sessions (
    token_hash TEXT PRIMARY KEY,
    principal  TEXT NOT NULL,
    expires_at TEXT NOT NULL,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS oauth_txns (
    state          TEXT PRIMARY KEY,
    client_id      TEXT NOT NULL,
    redirect_uri   TEXT NOT NULL,
    code_challenge TEXT NOT NULL,
    return_state   TEXT NOT NULL DEFAULT '',
    idp_verifier   TEXT NOT NULL DEFAULT '',
    expires_at     TEXT NOT NULL,
    created_at     TEXT NOT NULL
);
`, oplogID)
}

func (db *DB) addColumn(table, column, decl string) error {
	if db.dialect == DialectPostgres {
		_, err := db.conn.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN IF NOT EXISTS %s %s`, table, column, decl))
		return err
	}
	_, err := db.conn.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, column, decl))
	if err != nil && strings.Contains(err.Error(), "duplicate column") {
		return nil
	}
	return err
}

func (db *DB) migrateEmbeddingsToFloat32() error {
	var userVersion int
	if err := db.conn.QueryRow(`PRAGMA user_version`).Scan(&userVersion); err != nil {
		return err
	}
	if userVersion >= embeddingFloat32UserVersion {
		return nil
	}

	tx, err := db.conn.Begin()
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	rows, err := tx.Query(`SELECT id, embedding FROM insights WHERE embedding IS NOT NULL`)
	if err != nil {
		return fmt.Errorf("select embeddings: %w", err)
	}
	type migratedEmbedding struct {
		id   string
		blob []byte
	}
	var migrated []migratedEmbedding
	for rows.Next() {
		var id string
		var blob []byte
		if err := rows.Scan(&id, &blob); err != nil {
			rows.Close()
			return fmt.Errorf("scan embedding: %w", err)
		}
		vec := embed.DeserializeLegacyVector(blob)
		if vec == nil || !looksLikeLegacyVector(vec) {
			// Not a parseable legacy float64 blob (empty, malformed, or
			// already in float32 form) — leave it untouched. Aborting the
			// whole migration over one bad row would permanently block the
			// database from opening, and re-encoding non-legacy data here
			// would silently corrupt it.
			fmt.Fprintf(os.Stderr, "mnemon: skipping float32 migration for insight %s: embedding is not a legacy float64 vector (%d bytes)\n", id, len(blob))
			continue
		}
		migrated = append(migrated, migratedEmbedding{id: id, blob: embed.SerializeVector(vec)})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("scan embeddings: %w", err)
	}
	rows.Close()

	for _, item := range migrated {
		if _, err := tx.Exec(`UPDATE insights SET embedding = ? WHERE id = ?`, item.blob, item.id); err != nil {
			return fmt.Errorf("update embedding %s: %w", item.id, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, embeddingFloat32UserVersion)); err != nil {
		return fmt.Errorf("set user_version: %w", err)
	}

	return tx.Commit()
}

// looksLikeLegacyVector reports whether v's values are plausible for an
// embedding (finite and of reasonable magnitude). It guards against
// misreading an already-migrated float32 blob as legacy float64: reinterpreting
// arbitrary float32 bit patterns as float64 yields NaN, Inf, or extreme
// magnitudes with overwhelming probability, so a vector that looks "normal"
// is almost certainly genuine legacy data.
func looksLikeLegacyVector(v []float64) bool {
	for _, f := range v {
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e6 {
			return false
		}
	}
	return true
}

// migrateRemoveNarrativeEdges recreates the edges table without the 'narrative' type
// if the old CHECK constraint still allows it.
func (db *DB) migrateRemoveNarrativeEdges() error {
	// Probe whether the old schema allows 'narrative'
	_, testErr := db.conn.Exec(`INSERT INTO edges VALUES ('__test','__test','narrative',0,'{}',datetime('now'))`)
	if testErr != nil {
		return nil // current schema already rejects 'narrative', nothing to do
	}

	// Old schema — migrate within a transaction
	tx, err := db.conn.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	steps := []string{
		`DELETE FROM edges WHERE source_id = '__test'`,
		`DELETE FROM edges WHERE edge_type = 'narrative'`,
		`ALTER TABLE edges RENAME TO edges_old`,
		`CREATE TABLE edges (
			source_id   TEXT NOT NULL,
			target_id   TEXT NOT NULL,
			edge_type   TEXT NOT NULL CHECK(edge_type IN ('temporal','semantic','causal','entity')),
			weight      REAL DEFAULT 1.0,
			metadata    TEXT DEFAULT '{}',
			created_at  TEXT NOT NULL,
			PRIMARY KEY (source_id, target_id, edge_type),
			FOREIGN KEY (source_id) REFERENCES insights(id) ON DELETE CASCADE,
			FOREIGN KEY (target_id) REFERENCES insights(id) ON DELETE CASCADE
		)`,
		`INSERT INTO edges SELECT * FROM edges_old`,
		`DROP TABLE edges_old`,
		`CREATE INDEX IF NOT EXISTS idx_edges_source ON edges(source_id)`,
		`CREATE INDEX IF NOT EXISTS idx_edges_target ON edges(target_id)`,
		`CREATE INDEX IF NOT EXISTS idx_edges_type ON edges(edge_type)`,
	}
	for _, s := range steps {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("step %q: %w", s[:min(len(s), 40)], err)
		}
	}
	return tx.Commit()
}
