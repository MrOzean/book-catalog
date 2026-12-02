package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// driverName — регистрационное имя драйвера modernc.org/sqlite (чистый Go,
// без CGO, чтобы бинарник собирался кроссплатформенно).
const driverName = "sqlite"

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "storage.sqlite") }

// DB содержит отдельные пулы подключений для writer и readers.
// Writer ограничен одним соединением, поэтому писатели сериализуются
// на уровне database/sql. Readers используют отдельный пул в WAL-режиме.
type DB struct {
	writer  *sql.DB
	readers *sql.DB
}

// Open открывает файл базы дважды: writer-пул из одного соединения и
// reader-пул из maxReaders соединений. Разделение пулов — основа
// конкурентного доступа в WAL: читатели не блокируются писателем.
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

	logger().Info("sqlite database opened", "path", path, "max_readers", maxReaders)
	return &DB{writer: writer, readers: readers}, nil
}

// open собирает DSN с параметрами SQLite и открывает пул с фиксированным
// числом соединений.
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
	// Параметры SQLite:
	//   _busy_timeout=5000 — ждать освобождения заблокированной базы до 5 с
	//     (writer ждёт снапшоты readers при чекпоинте WAL);
	//   _foreign_keys=1 — включить FOREIGN KEY для каждого соединения;
	//   _journal_mode=WAL — журнал опережающей записи: читатели видят
	//     консистентный снапшот и не блокируются писателем;
	//   _synchronous=NORMAL — безопасно с WAL (фsync только при чекпоинтах)
	//     и заметно быстрее FULL на запись;
	//   _pragma=wal_autocheckpoint(0) — отключить авточекпоинт на коммите:
	//     чанкованный импорт коммитит сотни раз, и каждый авточекпоинт
	//     синхронно копировал бы WAL в основной файл внутри критического
	//     пути импорта (замерено: двукратное замедление). Чекпоинт — работа
	//     фонового maintenance и внеочередного прогона после импорта.
	query := dsn.Query()
	query.Set("_busy_timeout", "5000")
	query.Set("_foreign_keys", "1")
	query.Set("_journal_mode", "WAL")
	query.Set("_synchronous", "NORMAL")
	query.Set("_pragma", "wal_autocheckpoint(0)")
	dsn.RawQuery = query.Encode()

	db, err := sql.Open(driverName, dsn.String())
	if err != nil {
		return nil, err
	}
	// Лимиты пула фиксированные: writer всегда из 1 соединения (сериализация
	// записей), readers — из maxOpenConns. Без лимита idle database/sql
	// держал бы соединение на каждую горутину.
	db.SetMaxOpenConns(maxOpenConns)
	db.SetMaxIdleConns(maxOpenConns)
	db.SetConnMaxLifetime(0)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// Writer возвращает пул для пишущих операций (одно соединение).
func (db *DB) Writer() *sql.DB {
	return db.writer
}

// Reader возвращает пул для читающих операций в WAL-режиме.
func (db *DB) Reader() *sql.DB {
	return db.readers
}

// PingContext проверяет оба пула (writer и readers).
func (db *DB) PingContext(ctx context.Context) error {
	if err := db.writer.PingContext(ctx); err != nil {
		return fmt.Errorf("SQLite writer: %w", err)
	}
	if err := db.readers.PingContext(ctx); err != nil {
		return fmt.Errorf("SQLite readers: %w", err)
	}
	return nil
}

// PingReadersContext проверяет только reader-пул. Используется пробами
// готовности: writer-пул из одного соединения может быть занят длительной
// записью (импорт), но обслуживание чтения от этого не страдает — readiness
// не должен из-за этого падать.
func (db *DB) PingReadersContext(ctx context.Context) error {
	if err := db.readers.PingContext(ctx); err != nil {
		return fmt.Errorf("SQLite readers: %w", err)
	}
	return nil
}

// Close закрывает оба пула, агрегируя ошибки.
func (db *DB) Close() error {
	return errors.Join(db.writer.Close(), db.readers.Close())
}
