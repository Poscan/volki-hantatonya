package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"

	"github.com/grpc-ecosystem/grpc-gateway/v2/runtime"

	"surgut-transit/pkg/errs"
)

// healthService — gRPC health без REST-части.
type healthService struct{}

func (healthService) Register(s *grpc.Server) {
	healthpb.RegisterHealthServer(s, health.NewServer())
}

func (healthService) RegisterGateway(context.Context, *runtime.ServeMux, string, []grpc.DialOption) error {
	return nil
}

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()

	return l.Addr().(*net.TCPAddr).Port
}

func TestServerServesRESTAndGRPCOnOnePort(t *testing.T) {
	port := freePort(t)
	logger := zerolog.Nop()
	srv := New(Config{Host: "127.0.0.1", Port: port}, &logger).AddServices(healthService{})

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx) }()

	addr := "127.0.0.1:" + strconv.Itoa(port)
	var resp *http.Response
	var err error
	for range 50 {
		if resp, err = http.Get("http://" + addr + "/health"); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("REST /health: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "OK" {
		t.Fatalf("REST /health: %d %q", resp.StatusCode, body)
	}

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	callCtx, callCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer callCancel()
	hr, err := healthpb.NewHealthClient(conn).Check(callCtx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("gRPC health: %v", err)
	}
	if hr.GetStatus() != healthpb.HealthCheckResponse_SERVING {
		t.Fatalf("gRPC health status: %v", hr.GetStatus())
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run returned %v after shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

type notFoundError struct{ *errs.DomainError }

func TestErrorInterceptorMapsErrors(t *testing.T) {
	logger := zerolog.Nop()
	intercept := ErrorInterceptor(&logger)
	info := &grpc.UnaryServerInfo{FullMethod: "/test/Method"}

	cases := []struct {
		name    string
		err     error
		code    codes.Code
		message string
	}{
		{
			name:    "domain error",
			err:     &notFoundError{&errs.DomainError{Code: "shop_not_found", Message: "магазин 1 не заведён"}},
			code:    codes.InvalidArgument,
			message: "shop_not_found",
		},
		{
			name:    "infrastructure error",
			err:     &errs.InfrastructureError{Code: "find_shops_failed", Message: "ошибка", Cause: errors.New("boom")},
			code:    codes.Internal,
			message: "find_shops_failed",
		},
		{
			name:    "status passes through",
			err:     status.Error(codes.NotFound, "nope"),
			code:    codes.NotFound,
			message: "nope",
		},
		{
			name:    "plain error hides message",
			err:     errors.New("secret details"),
			code:    codes.Internal,
			message: "internal_error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := intercept(context.Background(), nil, info, func(context.Context, any) (any, error) {
				return nil, tc.err
			})
			st := status.Convert(err)
			if st.Code() != tc.code || st.Message() != tc.message {
				t.Fatalf("got %v %q, want %v %q", st.Code(), st.Message(), tc.code, tc.message)
			}
		})
	}
}
