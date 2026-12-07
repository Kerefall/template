// Package grpcerror - единственное место, где доменные ошибки превращаются в
// статус gRPC. Аналог domainerror в HTTP-слое.
package grpcerror

import (
	"context"
	"errors"
	"log/slog"

	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Kerefall/template/internal/domain/trip"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

type invalidArgumentError struct {
	detail string
}

func (e invalidArgumentError) Error() string {
	return e.detail
}

// InvalidArgument - ошибка разбора запроса на транспортном уровне: не UUID,
// не передано обязательное поле.
func InvalidArgument(detail string) error {
	return invalidArgumentError{detail: detail}
}

// Code выбирает код gRPC для ошибки. Таблица зафиксирована заданием:
//
//	валидация          -> INVALID_ARGUMENT
//	ErrTripNotFound    -> NOT_FOUND
//	ErrTripCompleted   -> FAILED_PRECONDITION
//	ErrDriverBusy      -> ALREADY_EXISTS
//	прочее             -> INTERNAL
//
// Плюс причины окончания потока WatchTripPositions: медленный клиент -
// RESOURCE_EXHAUSTED, остановка сервиса - UNAVAILABLE.
func Code(err error) (grpccodes.Code, string) {
	var (
		invalid    invalidArgumentError
		validation *trip.ValidationError
	)

	switch {
	case errors.As(err, &invalid):
		return grpccodes.InvalidArgument, invalid.detail
	case errors.As(err, &validation):
		return grpccodes.InvalidArgument, validation.Error()
	case errors.Is(err, trip.ErrTripNotFound):
		return grpccodes.NotFound, "trip was not found"
	case errors.Is(err, trip.ErrTripCompleted):
		return grpccodes.FailedPrecondition, "operation is not allowed for a completed trip"
	case errors.Is(err, trip.ErrDriverBusy):
		return grpccodes.AlreadyExists, "driver already has an active trip"
	case errors.Is(err, streams.ErrSlowSubscriber):
		return grpccodes.ResourceExhausted, "client is too slow, stream buffer overflowed"
	case errors.Is(err, streams.ErrHubClosed):
		return grpccodes.Unavailable, "service is shutting down"
	default:
		return grpccodes.Internal, "internal error"
	}
}

// Status превращает ошибку usecase в ошибку gRPC. Для INTERNAL причина пишется
// в лог и в спан, а клиент получает только общий текст.
func Status(ctx context.Context, log *slog.Logger, err error) error {
	if err == nil {
		return nil
	}

	code, msg := Code(err)
	if code == grpccodes.Internal {
		if log != nil {
			log.ErrorContext(ctx, "rpc failed", "error", err)
		}

		span := trace.SpanFromContext(ctx)
		span.RecordError(err)
		span.SetStatus(codes.Error, "internal error")
	}

	return status.Error(code, msg)
}
