package asset

import "embed"

const (
	OpenAPISpecName = "pkg/generated/api/api.swagger.json"
	WebDir          = "web"
)

//go:embed pkg/generated/api/api.swagger.json
var OpenAPISpec embed.FS

// Web — фронт: Leaflet-карта с автобусами (без сборки, статические файлы).
//
//go:embed all:web
var Web embed.FS
