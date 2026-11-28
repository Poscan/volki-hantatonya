package server

import (
	"context"
	"errors"
	"runtime/debug"

	"github.com/rs/zerolog"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"surgut-transit/pkg/apierror"
	"surgut-transit/pkg/errs"
)

// RecoveryInterceptor превращает панику обработчика в codes.Internal.
func RecoveryInterceptor(logger *zerolog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.Error().
					Str("code", "grpc_panic").
					Str("method", info.FullMethod).
					Any("panic", r).
					Bytes("stack", debug.Stack()).
					Msg("Запрос gRPC: паника в обработчике")

				err = status.Error(codes.Internal, "internal_error")
			}
		}()

		return handler(ctx, req)
	}
}

// ErrorInterceptor переводит ошибки сервиса в статусы gRPC и пишет их в лог.
func ErrorInterceptor(logger *zerolog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		resp, err := handler(ctx, req)
		if err == nil {
			return resp, nil
		}

		statusErr := toStatusError(err)
		st := status.Convert(statusErr)

		event := logger.Warn()
		msg := "Запрос gRPC: отклонён по правилам сервиса"
		if isFailure(st.Code()) {
			event = logger.Error()
			msg = "Запрос gRPC: сбой при обработке"
		}
		event.
			Err(err).
			Str("code", "grpc_request_error").
			Str("method", info.FullMethod).
			Str("grpc_code", st.Code().String()).
			Str("error_code", st.Message()).
			Msg(msg)

		return resp, statusErr
	}
}

func isFailure(code codes.Code) bool {
	switch code {
	case codes.Internal, codes.Unknown, codes.Unavailable, codes.DataLoss,
		codes.DeadlineExceeded, codes.Unimplemented, codes.ResourceExhausted:
		return true
	default:
		return false
	}
}

func toStatusError(err error) error {
	if apiErr, ok := errors.AsType[errs.APIError](err); ok {
		return apiErr.GetAPIError()
	}

	if _, ok := status.FromError(err); ok {
		return err
	}

	return apierror.Internal("internal_error").WithDetails(err.Error()).WithCause(err)
}
