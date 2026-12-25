package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

type Store struct {
	DB *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}

	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-65536)&_pragma=temp_store(MEMORY)", dbPath)
	sqlDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// Single writer avoids SQLITE_BUSY under concurrent writes while WAL allows fast reads.
	sqlDB.SetMaxOpenConns(4)
	sqlDB.SetMaxIdleConns(4)

	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{DB: sqlDB}
	if err := s.migrateSchema(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.DB.Close()
}

func (s *Store) migrateSchema() error {
	schema := `
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	tid TEXT NOT NULL,
	topic TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL DEFAULT '',
	last_seen INTEGER NOT NULL DEFAULT 0,
	UNIQUE(tid, topic)
);

CREATE TABLE IF NOT EXISTS wifi_networks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	ssid TEXT NOT NULL DEFAULT '',
	bssid TEXT NOT NULL DEFAULT '',
	first_seen INTEGER NOT NULL DEFAULT 0,
	last_seen INTEGER NOT NULL DEFAULT 0,
	point_count INTEGER NOT NULL DEFAULT 0,
	UNIQUE(ssid, bssid)
);

CREATE TABLE IF NOT EXISTS places (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	name TEXT NOT NULL,
	lat REAL NOT NULL,
	lon REAL NOT NULL,
	radius_m REAL NOT NULL DEFAULT 250,
	ssid TEXT NOT NULL DEFAULT '',
	bssid TEXT NOT NULL DEFAULT '',
	match_mode TEXT NOT NULL DEFAULT 'wifi_and_radius',
	color TEXT NOT NULL DEFAULT '#2563eb',
	priority INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS points (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	device_id INTEGER NOT NULL DEFAULT 1,
	tst INTEGER NOT NULL,
	lat REAL NOT NULL,
	lon REAL NOT NULL,
	acc REAL,
	alt REAL,
	vel REAL,
	cog REAL,
	batt INTEGER,
	bs INTEGER,
	conn TEXT NOT NULL DEFAULT '',
	trig TEXT NOT NULL DEFAULT '',
	wifi_id INTEGER,
	client_ip TEXT NOT NULL DEFAULT '',
	received_at INTEGER NOT NULL DEFAULT 0,
	source TEXT NOT NULL DEFAULT 'owntracks',
	source_id INTEGER
);

CREATE INDEX IF NOT EXISTS idx_points_tst_dev ON points(tst, device_id);
CREATE INDEX IF NOT EXISTS idx_points_wifi ON points(wifi_id) WHERE wifi_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS geocode_cache (
	grid_key TEXT PRIMARY KEY,
	label TEXT NOT NULL,
	city TEXT NOT NULL DEFAULT '',
	country TEXT NOT NULL DEFAULT '',
	lang TEXT NOT NULL DEFAULT '',
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS monthly_stats (
	ym TEXT PRIMARY KEY,
	year INTEGER NOT NULL,
	month INTEGER NOT NULL,
	point_count INTEGER NOT NULL DEFAULT 0,
	active_days INTEGER NOT NULL DEFAULT 0,
	distance_m REAL NOT NULL DEFAULT 0,
	countries_json TEXT NOT NULL DEFAULT '[]',
	cities_json TEXT NOT NULL DEFAULT '[]',
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS daily_proofs (
	day TEXT PRIMARY KEY,
	tz TEXT NOT NULL,
	from_tst INTEGER NOT NULL,
	to_tst INTEGER NOT NULL,
	point_count INTEGER NOT NULL,
	points_sha256 TEXT NOT NULL,
	prev_manifest_sha256 TEXT NOT NULL DEFAULT '',
	manifest_json TEXT NOT NULL,
	manifest_sha256 TEXT NOT NULL,
	tsa_url TEXT NOT NULL DEFAULT '',
	tsr_blob BLOB,
	sealed_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS shares (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	slug TEXT NOT NULL UNIQUE,
	name TEXT NOT NULL DEFAULT '',
	mode TEXT NOT NULL DEFAULT 'live',
	device_id INTEGER NOT NULL DEFAULT 0,
	from_tst INTEGER NOT NULL DEFAULT 0,
	to_tst INTEGER NOT NULL DEFAULT 0,
	live_trail_hours INTEGER NOT NULL DEFAULT 6,
	password_hash TEXT NOT NULL DEFAULT '',
	show_places INTEGER NOT NULL DEFAULT 1,
	allow_advanced_layers INTEGER NOT NULL DEFAULT 0,
	expires_at INTEGER NOT NULL DEFAULT 0,
	enabled INTEGER NOT NULL DEFAULT 1,
	view_count INTEGER NOT NULL DEFAULT 0,
	last_viewed_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL DEFAULT 0,
	updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_shares_slug ON shares(slug);
`
	if _, err := s.DB.Exec(schema); err != nil {
		return err
	}
	if err := s.ensureColumn("points", "client_ip", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	if err := s.ensureColumn("points", "received_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}
	if err := s.ensureColumn("geocode_cache", "lang", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return err
	}
	return s.ensureColumn("shares", "allow_advanced_layers", "INTEGER NOT NULL DEFAULT 0")
}

func (s *Store) ensureColumn(table, column, colDef string) error {
	rows, err := s.DB.Query(`PRAGMA table_info(` + table + `)`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var cid int
		var name, ctype string
		var notnull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
			return err
		}
		if name == column {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = s.DB.Exec(`ALTER TABLE ` + table + ` ADD COLUMN ` + column + ` ` + colDef)
	return err
}

func (s *Store) GetMeta(key string) (string, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM meta WHERE key = ?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return v, err
}

func (s *Store) SetMeta(key, value string) error {
	_, err := s.DB.Exec(`INSERT INTO meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
