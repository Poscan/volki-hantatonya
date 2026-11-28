package gateway

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"google.golang.org/grpc"

	"surgut-transit/pkg/grpc/server"
)

var restMethods = [...]string{
	http.MethodGet,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

type Middleware func(http.Handler) http.Handler

// PrefixGateway публикует REST-часть сервисов через собственный gateway mux,
// смонтированный в общий mux по префиксу: так на группу сервисов можно
// навесить свои HTTP-middleware.
type PrefixGateway struct {
	prefix      string
	services    []server.Service
	middlewares []Middleware
}

func NewPrefixGateway(prefix string, services ...server.Service) *PrefixGateway {
	return &PrefixGateway{
		prefix:   strings.TrimSuffix(prefix, "/"),
		services: services,
	}
}

// WithMiddlewares оборачивает REST-обработчики HTTP-middleware.
func (g *PrefixGateway) WithMiddlewares(middlewares ...Middleware) *PrefixGateway {
	g.middlewares = append(g.middlewares, middlewares...)

	return g
}

func (g *PrefixGateway) Register(s *grpc.Server) {
	for _, service := range g.services {
		service.Register(s)
	}
}

func (g *PrefixGateway) RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error {
	inner := server.NewGatewayMux()

	for _, service := range g.services {
		if err := service.RegisterGateway(ctx, inner, endpoint, opts); err != nil {
			return err
		}
	}

	var handler http.Handler = inner
	for _, middleware := range slices.Backward(g.middlewares) {
		handler = middleware(handler)
	}

	for _, method := range restMethods {
		if err := mux.HandlePath(method, g.prefix+"/**", func(w http.ResponseWriter, r *http.Request, _ map[string]string) {
			handler.ServeHTTP(w, r)
		}); err != nil {
			return err
		}
	}

	return nil
}

// DisableCORSMiddleware отвечает 200 на preflight-запросы OPTIONS.
func DisableCORSMiddleware() Middleware {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusOK)

				return
			}
			h.ServeHTTP(w, r)
		})
	}
}
