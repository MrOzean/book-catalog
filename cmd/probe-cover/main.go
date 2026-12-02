// probe-cover воспроизводит путь обложки вне HTTP-сервера: открывает файл
// через content.Service (с нормализацией вложенных контейнеров), печатает
// свойства потока (ReaderAt/Size) и пытается собрать обложку через
// covers.Service. Нужен для диагностики «open EPUB: zip: not a valid zip file».
//
//	go run ./cmd/probe-cover <fileId>
package main

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/google/uuid"

	catalogstore "bookcatalog/internal/catalog/sqlite"
	"bookcatalog/internal/config"
	"bookcatalog/internal/content"
	"bookcatalog/internal/covers"
	"bookcatalog/internal/iolimit"
	"bookcatalog/internal/storage"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: probe-cover <fileId>")
		os.Exit(2)
	}
	fileID, err := uuid.Parse(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "fileId:", err)
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	databases, err := storage.Open(cfg.DataDir, cfg.MaxDBReaders)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storage:", err)
		os.Exit(1)
	}
	defer databases.Close()

	publicationStore := catalogstore.NewPublicationStore(databases.Catalog)
	libraryStore := catalogstore.NewLibraryStore(databases.Catalog)
	contentService := content.NewService(publicationStore, libraryStore)

	ctx := context.Background()

	// 1) Что отдаёт content.OpenFile после нормализации.
	opened, err := contentService.OpenFile(ctx, fileID, "")
	if err != nil {
		fmt.Fprintln(os.Stderr, "OpenFile:", err)
		os.Exit(1)
	}
	fmt.Printf("normalized: name=%q format=%s size=%d readerAt=%v seeker=%v\n",
		opened.Name, opened.Format, opened.Size, opened.ReaderAt != nil, opened.Seeker != nil)

	if opened.ReaderAt != nil {
		archive, err := zip.NewReader(opened.ReaderAt, opened.Size)
		if err != nil {
			fmt.Println("zip.NewReader(ReaderAt, Size):", err)
			// Сверим с фактическим размером потока.
			data, _ := io.ReadAll(opened.Reader)
			fmt.Printf("actual stream bytes: %d (declared %d)\n", len(data), opened.Size)
		} else {
			fmt.Printf("zip.NewReader OK: %d entries\n", len(archive.File))
		}
	} else {
		fmt.Println("no ReaderAt — cover service would spool the stream")
	}
	_ = opened.Reader.Close()

	// 2) Полный путь covers.Service.
	coverService := covers.NewService(
		publicationStore,
		contentService,
		cfg.CacheDir+string(os.PathSeparator)+"covers-probe",
		slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug})),
		iolimit.New(2),
		time.Minute,
	)
	cover, err := coverService.Cover(ctx, fileID)
	if err != nil {
		fmt.Println("covers.Cover:", err)
		return
	}
	fmt.Printf("covers.Cover OK: %d bytes, %s\n", len(cover.Data), cover.ContentType)
}
