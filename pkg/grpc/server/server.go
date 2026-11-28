// Package server — gRPC-сервер с REST через gRPC-Gateway на одном порту:
// gRPC-запросы (HTTP/2, application/grpc) уходят в grpc.Server, остальные —
// в gateway mux.
package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"
	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/reflection"
	"google.golang.org/protobuf/encoding/protojson"
)

const shutdownTimeout = 15 * time.Second

// Service — gRPC-сервис со своей REST-частью.
type Service interface {
	Register(s *grpc.Server)
	RegisterGateway(ctx context.Context, mux *runtime.ServeMux, endpoint string, opts []grpc.DialOption) error
}

// Config — настройки сервера.
type Config struct {
	// Host — адрес, на котором слушает сервер; пусто — все интерфейсы
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
}

func (c Config) addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// endpoint — адрес, по которому gateway ходит в gRPC этого же процесса.
func (c Config) endpoint() string {
	host := c.Host
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}

	return net.JoinHostPort(host, strconv.Itoa(c.Port))
}

type Server struct {
	cfg          Config
	logger       *zerolog.Logger
	services     []Service
	interceptors []grpc.UnaryServerInterceptor
	streams      []grpc.StreamServerInterceptor
}

func New(cfg Config, logger *zerolog.Logger) *Server {
	return &Server{cfg: cfg, logger: logger}
}

func (s *Server) AddServices(services ...Service) *Server {
	s.services = append(s.services, services...)

	return s
}

func (s *Server) AddUnaryInterceptors(interceptors ...grpc.UnaryServerInterceptor) *Server {
	s.interceptors = append(s.interceptors, interceptors...)

	return s
}

func (s *Server) AddStreamInterceptors(interceptors ...grpc.StreamServerInterceptor) *Server {
	s.streams = append(s.streams, interceptors...)

	return s
}

// NewGatewayMux — mux gRPC-Gateway с JSON в snake_case (имена полей proto).
func NewGatewayMux(opts ...runtime.ServeMuxOption) *runtime.ServeMux {
	defaults := []runtime.ServeMuxOption{
		runtime.WithMarshalerOption(runtime.MIMEWildcard, &runtime.JSONPb{
			MarshalOptions:   protojson.MarshalOptions{UseProtoNames: true},
			UnmarshalOptions: protojson.UnmarshalOptions{DiscardUnknown: true},
		}),
	}

	return runtime.NewServeMux(append(defaults, opts...)...)
}

// Run запускает сервер и блокируется до отмены ctx, затем грациозно
// останавливает его.
func (s *Server) Run(ctx context.Context) error {
	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(s.interceptors...),
		grpc.ChainStreamInterceptor(s.streams...),
	)
	for _, service := range s.services {
		service.Register(grpcServer)
	}
	reflection.Register(grpcServer)

	mux := NewGatewayMux()
	dialOpts := []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}
	for _, service := range s.services {
		if err := service.RegisterGateway(ctx, mux, s.cfg.endpoint(), dialOpts); err != nil {
			return fmt.Errorf("register gateway: %w", err)
		}
	}
	if err := mux.HandlePath(http.MethodGet, "/health", func(w http.ResponseWriter, _ *http.Request, _ map[string]string) {
		_, _ = w.Write([]byte("OK"))
	}); err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:              s.cfg.addr(),
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ProtoMajor == 2 && strings.HasPrefix(r.Header.Get("Content-Type"), "application/grpc") {
				grpcServer.ServeHTTP(w, r)

				return
			}
			mux.ServeHTTP(w, r)
		}),
	}
	httpServer.Protocols = new(http.Protocols)
	httpServer.Protocols.SetHTTP1(true)
	httpServer.Protocols.SetUnencryptedHTTP2(true)

	listener, err := net.Listen("tcp", s.cfg.addr())
	if err != nil {
		return fmt.Errorf("listen %s: %w", s.cfg.addr(), err)
	}

	errCh := make(chan error, 1)
	go func() {
		s.logger.Info().
			Str("code", "server_start").
			Str("addr", listener.Addr().String()).
			Msg("Сервер gRPC + REST запущен")

		if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}

	s.logger.Info().Str("code", "server_shutdown").Msg("Сервер gRPC + REST: остановка")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		_ = httpServer.Close()
	}
	grpcServer.Stop()

	return <-errCh
}
