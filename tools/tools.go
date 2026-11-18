//go:build tools

// Пакет tools фиксирует инструменты генерации в go.mod. OpenAPI генерируется командой:
//
//	go generate ./cmd/book-catalog
package tools

import (
	_ "github.com/swaggo/swag/cmd/swag"
)
