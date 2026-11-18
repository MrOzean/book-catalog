package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const driverName = "sqlite"

// DB содержит отдельные пулы подключений для writer и readers.
// Writer ограничен одним соединением, поэтому писатели сериализуются
// на уровне database/sql. Readers используют отдельный пул в WAL-режиме.
type DB struct {
	writer  *sql.DB
	readers *sql.DB
}

func Open(path string, maxReaders int) (*DB, error) {
	if path == "" {
		return nil, errors.New("database path is required")
	}
	if maxReaders < 1 {
		return nil, fmt.Errorf("max readers must be positive, got %d", maxReaders)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory: %w", err)
	}

	writer, err := open(path, 1)
	if err != nil {
		return nil, fmt.Errorf("open SQLite writer: %w", err)
	}

	readers, err := open(path, maxReaders)
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("open SQLite readers: %w", err)
	}

	return &DB{writer: writer, readers: readers}, nil
}

func open(path string, maxOpenConns int) (*sql.DB, error) {
	absolutePath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	uriPath := filepath.ToSlash(absolutePath)
	if filepath.VolumeName(absolutePath) != "" {
		uriPath = "/" + uriPath
	}
	dsn := url.URL{
		Scheme: "file",
		Path:   uriPath,
	}
	query := dsn.Query()
	query.Set("_busy_timeout", "5000")
	query.Set("_foreign_keys", "1")
	query.Set("_journal_mode", "WAL")
	query.Set("_synchronous", "NORMAL")
	dsn.RawQuery = query.Encode()

	db, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxOpenConns)
	db.SetConnMaxLifetime(0)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) Writer() *sql.DB {
	return db.writer
}

func (db *DB) Reader() *sql.DB {
	return db.readers
}

func (db *DB) PingContext(ctx context.Context) error {
	if err := db.writer.PingContext(ctx); err != nil {
		return fmt.Errorf("SQLite writer: %w", err)
	}
	if err := db.readers.PingContext(ctx); err != nil {
		return fmt.Errorf("SQLite readers: %w", err)
	}
	return nil
}

func (db *DB) Close() error {
	return errors.Join(db.writer.Close(), db.readers.Close())
}
