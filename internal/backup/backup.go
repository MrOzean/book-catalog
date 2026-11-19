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
	"os"
	"path/filepath"
	"strings"
	"time"

	"bookcatalog/internal/storage"
	"bookcatalog/internal/storage/sqlite"
)

const manifestName = "backup.json"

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

	databaseFiles := []string{"catalog.sqlite", "users.sqlite"}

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

	manifest := Manifest{
		Version:   1,
		CreatedAt: time.Now().UTC(),
		Files:     []string{"catalog.sqlite", "users.sqlite"},
	}
	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return manifest, fmt.Errorf("encode manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, manifestName), encoded, 0o644); err != nil {
		return manifest, fmt.Errorf("write manifest: %w", err)
	}
	return manifest, nil
}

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
	for _, name := range []string{"catalog.sqlite", "users.sqlite"} {
		if _, err := os.Stat(filepath.Join(backupDir, name)); err != nil {
			return nil, fmt.Errorf("backup file %s is missing: %w", name, err)
		}
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}

	stamp := time.Now().UTC().Format("20060102-150405")
	var renamed []string
	for _, name := range []string{"catalog.sqlite", "users.sqlite", "catalog.sqlite-wal", "catalog.sqlite-shm", "users.sqlite-wal", "users.sqlite-shm"} {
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

	for _, name := range []string{"catalog.sqlite", "users.sqlite"} {
		source, err := os.ReadFile(filepath.Join(backupDir, name))
		if err != nil {
			return renamed, fmt.Errorf("read backup %s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(dataDir, name), source, 0o644); err != nil {
			return renamed, fmt.Errorf("restore %s: %w", name, err)
		}
	}
	return renamed, nil
}
