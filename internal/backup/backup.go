// Package backup — согласованные копии SQLite-баз приложения (catalog и
// users) через VACUUM INTO: онлайн-снапшот без WAL-остатков с компактификацией.
//
// Поисковые индексы Bleve, кэши обложек и prepared-файлы намеренно не
// копируются — они перестраиваемы. Backup крупных баз (десятки гигабайт)
// перезаписывает весь объём; это осознанный компромисс для периодического
// ручного копирования. File-level копия живого WAL-файла ненадёжна.
package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

// manifestName — имя JSON-манифеста копии внутри директории бэкапа.
const manifestName = "backup.json"

// logger возвращает логгер пакета с меткой компонента.
func logger() *slog.Logger { return slog.Default().With("component", "backup") }

// Manifest — описание копии: версия формата, время создания и состав файлов.
type Manifest struct {
	Version   int       `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
	Files     []string  `json:"files"`
}

// Backup создаёт в outDir консистентные копии catalog.sqlite и users.sqlite.
// Существующие файлы в outDir не перезаписываются — целевая директория
// должна быть пустой или отсутствовать.
func Backup(ctx context.Context, databases *storage.Databases, outDir string) (Manifest, error) {
	if outDir == "" {
		return Manifest{}, errors.New("output directory is required")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return Manifest{}, fmt.Errorf("create backup directory: %w", err)
	}

	started := time.Now()
	databaseFiles := []string{"catalog.sqlite", "users.sqlite", "genres.sqlite"}

	targets := make([]string, 0, len(databaseFiles))
	for _, name := range databaseFiles {
		targets = append(targets, filepath.Join(outDir, name))
	}
	for _, target := range targets {
		if _, err := os.Stat(target); err == nil {
			return Manifest{}, fmt.Errorf("backup target already exists: %s (remove it or choose another directory)", target)
		}
	}

	if err := vacuumInto(ctx, databases.Catalog, targets[0]); err != nil {
		return Manifest{}, fmt.Errorf("backup catalog database: %w", err)
	}
	if err := vacuumInto(ctx, databases.Users, targets[1]); err != nil {
		return Manifest{}, fmt.Errorf("backup users database: %w", err)
	}
	if err := vacuumInto(ctx, databases.Genres, targets[2]); err != nil {
		return Manifest{}, fmt.Errorf("backup genres database: %w", err)
	}

	manifest := Manifest{
		Version:   1,
		CreatedAt: time.Now().UTC(),
		Files:     []string{"catalog.sqlite", "users.sqlite", "genres.sqlite"},
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, manifestName), encoded, 0o644); err != nil {
		return manifest, fmt.Errorf("write manifest: %w", err)
	}
	logger().Info(
		"backup completed",
		"path", outDir,
		"count", len(targets),
		"bytes", backupSize(targets),
		"duration", time.Since(started).String(),
	)
	return manifest, nil
}

// backupSize суммирует размеры созданных файлов копии; нечитаемые файлы
// (чего быть не должно — только что записаны) дают 0.
func backupSize(paths []string) int64 {
	var total int64
	for _, path := range paths {
		if info, err := os.Stat(path); err == nil {
			total += info.Size()
		}
	}
	return total
}

// vacuumInto копирует базу через VACUUM INTO — онлайн-снапшот без WAL-остатков.
func vacuumInto(ctx context.Context, database *sqlite.DB, target string) error {
	// VACUUM INTO не принимает параметры: путь экранируется удвоением
	// одинарных кавычек.
	escaped := strings.ReplaceAll(target, "'", "''")
	if _, err := database.Writer().ExecContext(ctx, "VACUUM INTO '"+escaped+"'"); err != nil {
		return err
	}
	return nil
}

// Restore копирует базы из backupDir в dataDir. Существующие файлы баз
// (и их WAL/SHM) переименовываются в *.bak-<timestamp>. Сервер на момент
// восстановления должен быть остановлен.
func Restore(_ context.Context, dataDir, backupDir string) ([]string, error) {
	if dataDir == "" || backupDir == "" {
		return nil, errors.New("data directory and backup directory are required")
	}
	for _, name := range []string{"catalog.sqlite", "users.sqlite", "genres.sqlite"} {
		if _, err := os.Stat(filepath.Join(backupDir, name)); err != nil {
			return nil, fmt.Errorf("backup file %s is missing: %w", name, err)
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	started := time.Now()
	stamp := time.Now().UTC().Format("20060102-150405")
	var renamed []string
	for _, name := range []string{
		"catalog.sqlite", "users.sqlite", "genres.sqlite",
		"catalog.sqlite-wal", "catalog.sqlite-shm",
		"users.sqlite-wal", "users.sqlite-shm",
		"genres.sqlite-wal", "genres.sqlite-shm",
	} {
		current := filepath.Join(dataDir, name)
		if _, err := os.Stat(current); err != nil {
			continue
		}
		backup := filepath.Join(dataDir, name+".bak-"+stamp)
		if err := os.Rename(current, backup); err != nil {
			return renamed, fmt.Errorf("preserve existing %s: %w", name, err)
		}
		renamed = append(renamed, backup)
	}

	var restoredBytes int64
	for _, name := range []string{"catalog.sqlite", "users.sqlite"} {
		source, err := os.ReadFile(filepath.Join(backupDir, name))
		if err != nil {
			return renamed, fmt.Errorf("read backup %s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, name), source, 0o644); err != nil {
			return renamed, fmt.Errorf("restore %s: %w", name, err)
		}
		restoredBytes += int64(len(source))
	}
	logger().Info(
		"restore completed",
		"path", dataDir,
		"backup_path", backupDir,
		"count", 2,
		"bytes", restoredBytes,
		"renamed", len(renamed),
		"duration", time.Since(started).String(),
	)
	return renamed, nil
}
