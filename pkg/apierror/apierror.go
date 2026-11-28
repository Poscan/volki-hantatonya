// Package apierror — ошибка API с машиночитаемым кодом, которая сама
// переводится в статус gRPC (а через gRPC-Gateway — в HTTP-статус).
package apierror

import (
	"fmt"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Code string

const (
	CodeBadRequest         Code = "bad_request"         // 400
	CodeNotFound           Code = "not_found"           // 404
	CodeConflict           Code = "conflict"            // 409
	CodeFailedPrecondition Code = "failed_precondition" // 400 (gateway)
	CodeInternal           Code = "internal_error"      // 500
)

// ErrorDomain — домен ErrorInfo в деталях статуса gRPC.
const ErrorDomain = "apierror"

var grpcCodes = map[Code]codes.Code{
	CodeBadRequest:         codes.InvalidArgument,
	CodeNotFound:           codes.NotFound,
	CodeConflict:           codes.AlreadyExists,
	CodeFailedPrecondition: codes.FailedPrecondition,
	CodeInternal:           codes.Internal,
}

// Error — ошибка API. Message — машиночитаемый код ошибки сервиса
// (например, "shop_not_found"), Details — человекочитаемая цепочка причин.
type Error struct {
	Code    Code
	Message string
	Details string

	cause error
}

func New(code Code, message string) *Error {
	return &Error{Code: code, Message: message}
}

func NotFound(message string) *Error           { return New(CodeNotFound, message) }
func BadRequest(message string) *Error         { return New(CodeBadRequest, message) }
func Conflict(message string) *Error           { return New(CodeConflict, message) }
func FailedPrecondition(message string) *Error { return New(CodeFailedPrecondition, message) }
func Internal(message string) *Error           { return New(CodeInternal, message) }

func (e *Error) Error() string {
	if e.Details != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Details)
	}

	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *Error) Unwrap() error {
	return e.cause
}

func (e *Error) WithDetails(details string) *Error {
	clone := *e
	clone.Details = details

	return &clone
}

func (e *Error) WithCause(err error) *Error {
	clone := *e
	clone.cause = err

	return &clone
}

// GRPCCode — код gRPC, соответствующий коду ошибки.
func (e *Error) GRPCCode() codes.Code {
	if c, ok := grpcCodes[e.Code]; ok {
		return c
	}

	return codes.Internal
}

// GRPCStatus реализует интерфейс, который распознаёт status.FromError.
func (e *Error) GRPCStatus() *status.Status {
	st := status.New(e.GRPCCode(), e.Message)

	if withInfo, err := st.WithDetails(&errdetails.ErrorInfo{Reason: string(e.Code), Domain: ErrorDomain}); err == nil {
		st = withInfo
	}

	if e.Details != "" {
		if withDebug, err := st.WithDetails(&errdetails.DebugInfo{Detail: e.Details}); err == nil {
			st = withDebug
		}
	}

	return st
}
