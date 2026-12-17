package readingsqlite

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"bookcatalog/internal/reading"
	"bookcatalog/internal/storage/sqlite"
)

// ReadStatusSets возвращает эффективные статусы пользователя:
// done — read_marks (явный done или fraction ≥ порога); want/reading — явный
// статус, не перекрытый read_marks; прогресс без статуса считается reading.
func (store *Store) ReadStatusSets(
	ctx context.Context,
	userID uuid.UUID,
) (map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, map[uuid.UUID]struct{}, error) {
	done, err := store.ReadSet(ctx, userID)
	if err != nil {
		return nil, nil, nil, err
	}
	statuses := make(map[uuid.UUID]reading.Status)
	rows, err := store.db.Reader().QueryContext(ctx, `
		SELECT publication_id, status FROM reading_status WHERE user_id = ?
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query reading statuses: %w", err)
	}
	for rows.Next() {
		var raw []byte
		var status string
		if err := rows.Scan(&raw, &status); err != nil {
			rows.Close()
			return nil, nil, nil, fmt.Errorf("scan reading status: %w", err)
		}
		id, err := sqlite.DecodeUUID(raw)
		if err != nil {
			rows.Close()
			return nil, nil, nil, fmt.Errorf("decode reading status publication ID: %w", err)
		}
		statuses[id] = reading.Status(status)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, err
	}
	rows.Close()

	progress := make(map[uuid.UUID]struct{})
	rows, err = store.db.Reader().QueryContext(ctx, `
		SELECT DISTINCT publication_id FROM reading_progress WHERE user_id = ?
	`, sqlite.EncodeUUID(userID))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("query progress publications: %w", err)
	}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, nil, nil, fmt.Errorf("scan progress publication: %w", err)
		}
		id, err := sqlite.DecodeUUID(raw)
		if err != nil {
			rows.Close()
			return nil, nil, nil, fmt.Errorf("decode progress publication ID: %w", err)
		}
		progress[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, err
	}
	rows.Close()

	want := make(map[uuid.UUID]struct{})
	readingSet := make(map[uuid.UUID]struct{})
	for id, status := range statuses {
		if _, isDone := done[id]; isDone {
			continue
		}
		if status == reading.StatusWant {
			want[id] = struct{}{}
		} else {
			readingSet[id] = struct{}{}
		}
	}
	for id := range progress {
		if _, isDone := done[id]; isDone {
			continue
		}
		if _, hasStatus := statuses[id]; !hasStatus {
			readingSet[id] = struct{}{}
		}
	}
	return want, readingSet, done, nil
}

// ReadStatusUsersByPublications возвращает пользователей публикаций по
// эффективным статусам: done из read_marks; want/reading — из reading_status
// (кроме прочитанных); прогресс без статуса добавляет пользователя в reading.
func (store *Store) ReadStatusUsersByPublications(
	ctx context.Context,
	publicationIDs []uuid.UUID,
) (map[uuid.UUID]reading.StatusUsers, error) {
	result := make(map[uuid.UUID]reading.StatusUsers)
	doneByPub, err := store.ReadUsersByPublications(ctx, publicationIDs)
	if err != nil {
		return nil, err
	}
	doneSet := make(map[[2]uuid.UUID]struct{})
	for publicationID, users := range doneByPub {
		entry := result[publicationID]
		entry.Done = users
		result[publicationID] = entry
		for _, userID := range users {
			doneSet[[2]uuid.UUID{publicationID, userID}] = struct{}{}
		}
	}
	statusSet := make(map[[2]uuid.UUID]struct{})
	for start := 0; start < len(publicationIDs); start += readSetChunkSize {
		chunk := publicationIDs[start:min(start+readSetChunkSize, len(publicationIDs))]
		placeholders := strings.Repeat("?,", len(chunk))
		args := make([]any, len(chunk))
		for i, id := range chunk {
			args[i] = sqlite.EncodeUUID(id)
		}
		rows, err := store.db.Reader().QueryContext(ctx, `
			SELECT publication_id, user_id, status FROM reading_status
			WHERE publication_id IN (`+placeholders[:len(placeholders)-1]+`)
		`, args...)
		if err != nil {
			return nil, fmt.Errorf("query status users: %w", err)
		}
		for rows.Next() {
			var pubRaw, userRaw []byte
			var status string
			if err := rows.Scan(&pubRaw, &userRaw, &status); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan status users: %w", err)
			}
			publicationID, err := sqlite.DecodeUUID(pubRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode status users publication ID: %w", err)
			}
			userID, err := sqlite.DecodeUUID(userRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode status users user ID: %w", err)
			}
			key := [2]uuid.UUID{publicationID, userID}
			statusSet[key] = struct{}{}
			if _, isDone := doneSet[key]; isDone {
				continue
			}
			entry := result[publicationID]
			if status == string(reading.StatusWant) {
				entry.Want = append(entry.Want, userID)
			} else {
				entry.Reading = append(entry.Reading, userID)
			}
			result[publicationID] = entry
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate status users: %w", err)
		}
		rows.Close()

		rows, err = store.db.Reader().QueryContext(ctx, `
			SELECT DISTINCT publication_id, user_id FROM reading_progress
			WHERE publication_id IN (`+placeholders[:len(placeholders)-1]+`)
		`, args...)
		if err != nil {
			return nil, fmt.Errorf("query progress users: %w", err)
		}
		for rows.Next() {
			var pubRaw, userRaw []byte
			if err := rows.Scan(&pubRaw, &userRaw); err != nil {
				rows.Close()
				return nil, fmt.Errorf("scan progress users: %w", err)
			}
			publicationID, err := sqlite.DecodeUUID(pubRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode progress users publication ID: %w", err)
			}
			userID, err := sqlite.DecodeUUID(userRaw)
			if err != nil {
				rows.Close()
				return nil, fmt.Errorf("decode progress users user ID: %w", err)
			}
			key := [2]uuid.UUID{publicationID, userID}
			if _, isDone := doneSet[key]; isDone {
				continue
			}
			if _, hasStatus := statusSet[key]; hasStatus {
				continue
			}
			entry := result[publicationID]
			entry.Reading = append(entry.Reading, userID)
			result[publicationID] = entry
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, fmt.Errorf("iterate progress users: %w", err)
		}
		rows.Close()
	}
	return result, nil
}
