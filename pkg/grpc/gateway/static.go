package gateway

import (
	"context"
	"io/fs"
	"net/http"
	"strings"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"
)

const indexFile = "index.html"

// StaticService раздаёт встроенный фронт по префиксу; корень сайта
// перенаправляет на него.
type StaticService struct {
	prefix string
	files  fs.FS
}

func NewStaticService(prefix string, files fs.FS) *StaticService {
	return &StaticService{prefix: strings.TrimSuffix(prefix, "/"), files: files}
}

func (s *StaticService) Register(_ *grpc.Server) {}

func (s *StaticService) RegisterGateway(_ context.Context, mux *runtime.ServeMux, _ string, _ []grpc.DialOption) error {
	redirect := func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
		http.Redirect(w, r, s.prefix+"/", http.StatusFound)
	}
	if err := mux.HandlePath(http.MethodGet, "/", redirect); err != nil {
		return err
	}
	if err := mux.HandlePath(http.MethodGet, s.prefix, redirect); err != nil {
		return err
	}

	return mux.HandlePath(http.MethodGet, s.prefix+"/**", s.serve)
}

func (s *StaticService) serve(w http.ResponseWriter, r *http.Request, _ map[string]string) {
	name := strings.TrimPrefix(r.URL.Path, s.prefix+"/")
	if info, err := fs.Stat(s.files, name); name == "" || err != nil || info.IsDir() {
		name = indexFile
	}
	if name == indexFile {
		w.Header().Set("Cache-Control", "no-cache")
	}

	http.ServeFileFS(w, r, s.files, name)
}
