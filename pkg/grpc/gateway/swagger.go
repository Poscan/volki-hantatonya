package gateway

import (
	"context"
	"html/template"
	"io/fs"
	"net/http"
	"strings"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
)

const (
	SpecPath    = "/openapi.json"
	SwaggerPath = "/swagger"
)

var swaggerHTML = template.Must(template.New("swagger").Parse(`<!DOCTYPE html>
<html>
<head>
	<title>Swagger API Documentation</title>
	<link rel="stylesheet" type="text/css" href="https://unpkg.com/swagger-ui-dist@5.9.0/swagger-ui.css">
</head>
<body>
	<div id="swagger-ui"></div>
	<script src="https://unpkg.com/swagger-ui-dist@5.9.0/swagger-ui-bundle.js"></script>
	<script>
		window.onload = function() {
			window.ui = SwaggerUIBundle({
				url: {{.}},
				dom_id: '#swagger-ui',
				presets: [SwaggerUIBundle.presets.apis, SwaggerUIBundle.SwaggerUIStandalonePreset],
				layout: "BaseLayout"
			});
		};
	</script>
</body>
</html>
`))

// SwaggerService отдаёт OpenAPI-спецификацию и Swagger UI.
type SwaggerService struct {
	enabled  bool
	specFile fs.FS
	specName string
}

func NewSwaggerService(enabled bool, specFile fs.FS, specName string) *SwaggerService {
	return &SwaggerService{
		enabled:  enabled,
		specFile: specFile,
		specName: specName,
	}
}

func (s *SwaggerService) Register(_ *grpc.Server) {}

func (s *SwaggerService) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	if !s.enabled {
		return nil
	}

	spec, err := fs.ReadFile(s.specFile, s.specName)
	if err != nil {
		return err
	}

	var page strings.Builder
	if err := swaggerHTML.Execute(&page, SpecPath); err != nil {
		return err
	}
	html := []byte(page.String())

	if err := mux.HandlePath(http.MethodGet, SpecPath, func(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(spec)
	}); err != nil {
		return err
	}

	return mux.HandlePath(http.MethodGet, SwaggerPath, func(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(html)
	})
}
