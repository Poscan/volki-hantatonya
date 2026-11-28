// Package errs — базовые ошибки слоёв сервиса: доменные (ошибка клиента)
// и инфраструктурные (сбой хранилища и прочего окружения).
package errs

import (
	"errors"
	"strings"

	"surgut-transit/pkg/apierror"
)

// APIError — ошибка, которая знает, как отдать себя клиенту API.
type APIError interface {
	error
	GetAPIError() *apierror.Error
}

// DomainError — нарушение правил предметной области; по умолчанию 400.
type DomainError struct {
	Code    string
	Message string
	Cause   error
}

func (e *DomainError) GetAPIError() *apierror.Error {
	return apierror.
		BadRequest(e.Code).
		WithDetails(ComputeErrorDetails(e)).
		WithCause(e)
}

func (e *DomainError) Error() string {
	return e.Message
}

func (e *DomainError) Unwrap() error {
	return e.Cause
}

// InfrastructureError — сбой окружения (БД и т.п.); всегда 500.
type InfrastructureError struct {
	Code    string
	Message string
	Cause   error
}

func (e *InfrastructureError) GetAPIError() *apierror.Error {
	return apierror.
		Internal(e.Code).
		WithDetails(ComputeErrorDetails(e)).
		WithCause(e)
}

func (e *InfrastructureError) Error() string {
	return e.Message
}

func (e *InfrastructureError) Unwrap() error {
	return e.Cause
}

// ComputeErrorDetails склеивает сообщения всей цепочки причин через ": ".
func ComputeErrorDetails(err error) string {
	var messages []string
	collectMessages(err, &messages)

	return strings.Join(messages, ": ")
}

func collectMessages(err error, messages *[]string) {
	if err == nil {
		return
	}

	*messages = append(*messages, err.Error())

	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		for _, unwrapped := range multi.Unwrap() {
			collectMessages(unwrapped, messages)
		}

		return
	}

	collectMessages(errors.Unwrap(err), messages)
}
