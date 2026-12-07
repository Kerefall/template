// Package tripcommands - обработчик сообщений CreateTripCommand из
// trip.commands.v1. Создаёт поездку через тот же usecase, что и HTTP и gRPC,
// идемпотентно по command_id. То, что обработать не удалось, уезжает в DLQ.
package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
)

// Результаты обработки (tripgo.commands.consumed{result}).
const (
	ResultOK        = "ok"
	ResultDuplicate = "duplicate"
	ResultDLQ       = "dlq"
)

// Причины отправки в DLQ (заголовок dlq.reason).
const (
	ReasonInvalidMessage   = "invalid_message"
	ReasonValidationFailed = "validation_failed"
	ReasonDriverBusy       = "driver_busy"
	ReasonProcessingFailed = "processing_failed"
)

// Заголовки, которые добавляются к сообщению в DLQ.
const (
	HeaderReason            = "dlq.reason"
	HeaderError             = "dlq.error"
	HeaderOriginalTopic     = "dlq.original_topic"
	HeaderOriginalPartition = "dlq.original_partition"
	HeaderOriginalOffset    = "dlq.original_offset"
	HeaderOccurredAt        = "dlq.occurred_at"
)

type Handler struct {
	usecase  usecase
	dlq      producer
	metrics  metrics
	log      *slog.Logger
	dlqTopic string
	timeout  time.Duration
	now      func() time.Time
}

func New(
	usecase usecase,
	dlq producer,
	metrics metrics,
	log *slog.Logger,
	dlqTopic string,
	timeout time.Duration,
	now func() time.Time,
) *Handler {
	return &Handler{
		usecase:  usecase,
		dlq:      dlq,
		metrics:  metrics,
		log:      log,
		dlqTopic: dlqTopic,
		timeout:  timeout,
		now:      now,
	}
}

// Handle обрабатывает одну команду. Ретраев нет: всё, что не обработалось,
// сразу уезжает в DLQ, и оффсет коммитится - битое сообщение не блокирует
// партицию. Ошибка возвращается, только если сообщение не удалось даже
// положить в DLQ (или сервис останавливается посреди обработки): тогда оффсет
// не коммитится и сообщение придёт снова.
func (h *Handler) Handle(ctx context.Context, msg model.Message) error {
	cmd, err := parseCommand(msg.Value)
	if err != nil {
		return h.toDLQ(ctx, msg, ReasonInvalidMessage, err)
	}

	ucCtx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	created, err := h.usecase.CreateFromCommand(ucCtx, cmd.CommandID, cmd.Input)

	var validation *trip.ValidationError
	switch {
	case err == nil:
		h.metrics.CommandConsumed(ctx, ResultOK)
		h.log.InfoContext(ctx, "trip command processed",
			"command_id", cmd.CommandID.String(), "trip_id", created.ID.String())

		return nil
	case errors.Is(err, trip.ErrCommandProcessed):
		// Повторная доставка - штатная работа at-least-once, а не сбой.
		h.metrics.CommandConsumed(ctx, ResultDuplicate)
		h.log.InfoContext(ctx, "trip command already processed, skipped",
			"command_id", cmd.CommandID.String())

		return nil
	case ctx.Err() != nil:
		// Сервис останавливается: это не проблема сообщения, в DLQ его не кладём.
		return fmt.Errorf("process command %s: %w", cmd.CommandID, err)
	case errors.As(err, &validation):
		return h.toDLQ(ctx, msg, ReasonValidationFailed, err)
	case errors.Is(err, trip.ErrDriverBusy):
		// Новая команда, но у водителя уже есть активная поездка: конфликт.
		return h.toDLQ(ctx, msg, ReasonDriverBusy, err)
	default:
		// В том числе моргнувшая бд: без ретраев такое сообщение тоже теряется
		// в DLQ (упрощение работы 4, см. README).
		return h.toDLQ(ctx, msg, ReasonProcessingFailed, err)
	}
}

// toDLQ кладёт сообщение в DLQ как есть (ключ, тело, исходные заголовки) и
// добавляет заголовки dlq.*.
func (h *Handler) toDLQ(ctx context.Context, msg model.Message, reason string, cause error) error {
	headers := make([]model.Header, 0, len(msg.Headers)+6)
	for _, hdr := range msg.Headers {
		// Контекст трейса публикации в DLQ проставит продюсер заново.
		if hdr.Key == "traceparent" || hdr.Key == "tracestate" {
			continue
		}
		headers = append(headers, hdr)
	}
	headers = append(headers,
		model.Header{Key: HeaderReason, Value: reason},
		model.Header{Key: HeaderError, Value: cause.Error()},
		model.Header{Key: HeaderOriginalTopic, Value: msg.Topic},
		model.Header{Key: HeaderOriginalPartition, Value: strconv.FormatInt(int64(msg.Partition), 10)},
		model.Header{Key: HeaderOriginalOffset, Value: strconv.FormatInt(msg.Offset, 10)},
		model.Header{Key: HeaderOccurredAt, Value: h.now().UTC().Format(time.RFC3339)},
	)

	err := h.dlq.Produce(ctx, model.Message{
		Topic:   h.dlqTopic,
		Key:     msg.Key,
		Value:   msg.Value,
		Headers: headers,
	})
	if err != nil {
		return fmt.Errorf("send message to dlq: %w", err)
	}

	h.metrics.CommandConsumed(ctx, ResultDLQ)
	h.log.ErrorContext(ctx, "trip command sent to dlq",
		"reason", reason,
		"error", cause.Error(),
		"topic", msg.Topic,
		"partition", msg.Partition,
		"offset", msg.Offset,
	)

	return nil
}

// command - разобранная команда.
type command struct {
	CommandID uuid.UUID
	Input     model.CreateTripInput
	IssuedAt  time.Time
}
