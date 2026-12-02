// probe-pragma печатает фактические PRAGMA-настройки writer- и reader-
// соединений пула: проверка, что параметры DSN (journal_mode, synchronous,
// busy_timeout) реально применяются драйвером, плюс wal_autocheckpoint.
//
//	go run ./cmd/probe-pragma [путь к catalog.sqlite]
package main

import (
	"context"
	"fmt"
	"os"

	"bookcatalog/internal/storage/sqlite"
)

func main() {
	path := "data/catalog.sqlite"
	if len(os.Args) > 1 {
		path = os.Args[1]
	}
	database, err := sqlite.Open(path, 2)
	if err != nil {
		fmt.Fprintln(os.Stderr, "open:", err)
		os.Exit(1)
	}
	defer database.Close()

	ctx := context.Background()
	for _, pragma := range []string{"journal_mode", "synchronous", "busy_timeout", "wal_autocheckpoint", "foreign_keys"} {
		var writerValue, readerValue any
		if err := database.Writer().QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&writerValue); err != nil {
			fmt.Printf("%-18s writer error: %v\n", pragma, err)
			continue
		}
		if err := database.Reader().QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&readerValue); err != nil {
			fmt.Printf("%-18s reader error: %v\n", pragma, err)
			continue
		}
		fmt.Printf("%-18s writer=%v reader=%v\n", pragma, writerValue, readerValue)
	}
}
