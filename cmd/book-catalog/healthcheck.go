package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"bookcatalog/internal/config"
)

// runHealthcheck проверяет HTTP liveness уже запущенного сервера. Команде не
// нужны SQLite и остальные зависимости backend, поэтому она подходит для
// Docker HEALTHCHECK и внешнего мониторинга standalone-процесса.
func runHealthcheck(arguments []string, cfg config.Config) error {
	flags := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	endpoint := flags.String("url", "", "URL проверки (по умолчанию http://127.0.0.1:<port>/healthz)")
	timeout := flags.Duration("timeout", 5*time.Second, "таймаут HTTP-запроса")
	if err := flags.Parse(arguments); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("healthcheck does not accept positional arguments")
	}
	if *timeout <= 0 {
		return fmt.Errorf("flag -timeout must be a positive duration")
	}

	url := *endpoint
	if url == "" {
		url = "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.HTTPPort)) + "/healthz"
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	if err := checkHealth(ctx, http.DefaultClient, url); err != nil {
		return err
	}
	fmt.Printf("healthcheck ok: url=%s status=%d\n", url, http.StatusOK)
	return nil
}

func checkHealth(ctx context.Context, client *http.Client, url string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("create healthcheck request: %w", err)
	}
	request.Header.Set("User-Agent", "book-catalog-healthcheck")

	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("healthcheck request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned %s", response.Status)
	}
	return nil
}
