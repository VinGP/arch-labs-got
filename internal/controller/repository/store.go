package repository

import (
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"sync"

	_ "github.com/mattn/go-sqlite3"
)

//go:generate go run go.uber.org/mock/mockgen -source=store.go -destination=../../../test/mocks/store.go -package=mocks Store

type Store interface {
	Load() (map[string][]byte, error)
	Save(room string, state []byte) error
	Delete(room string) error
	Close() error
}

type Memory struct {
	mu    sync.Mutex
	rooms map[string][]byte
}

func NewMemory() *Memory { return &Memory{rooms: make(map[string][]byte)} }
func (m *Memory) Load() (map[string][]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := maps.Clone(m.rooms)
	for room, b := range out {
		out[room] = append([]byte(nil), b...)
	}
	return out, nil
}
func (m *Memory) Save(room string, b []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rooms[room] = append([]byte(nil), b...)
	return nil
}
func (m *Memory) Delete(room string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.rooms, room)
	return nil
}
func (m *Memory) Close() error { return nil }

type SQLite struct{ db *sql.DB }

func OpenSQLite(path string) (*SQLite, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA synchronous=FULL", "PRAGMA busy_timeout=5000", "CREATE TABLE IF NOT EXISTS rooms (name TEXT PRIMARY KEY, state BLOB NOT NULL)"} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &SQLite{db}, nil
}
func (s *SQLite) Load() (map[string][]byte, error) {
	rows, err := s.db.Query("SELECT name,state FROM rooms")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string][]byte)
	for rows.Next() {
		var name string
		var b []byte
		if err = rows.Scan(&name, &b); err != nil {
			return nil, err
		}
		result[name] = b
	}
	return result, rows.Err()
}
func (s *SQLite) Save(room string, b []byte) error {
	_, err := s.db.Exec("INSERT INTO rooms(name,state) VALUES(?,?) ON CONFLICT(name) DO UPDATE SET state=excluded.state", room, b)
	return err
}
func (s *SQLite) Delete(room string) error {
	_, err := s.db.Exec("DELETE FROM rooms WHERE name=?", room)
	return err
}
func (s *SQLite) Close() error { return s.db.Close() }
