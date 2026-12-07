package tripcommands_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Kerefall/template/internal/consumer/tripcommands"
	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
)

const (
	commandsTopic = "trip.commands.v1"
	dlqTopic      = "trip.commands.v1.dlq"
)

var fixedNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

type fixture struct {
	uc      *Mockusecase
	dlq     *Mockproducer
	metrics *Mockmetrics
	h       *tripcommands.Handler
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := fixture{
		uc:      NewMockusecase(ctrl),
		dlq:     NewMockproducer(ctrl),
		metrics: NewMockmetrics(ctrl),
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.h = tripcommands.New(f.uc, f.dlq, f.metrics, log, dlqTopic, time.Second, func() time.Time { return fixedNow })

	return f
}

const validBody = `{
  "command_id": "3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73",
  "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
  "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
  "start_point": { "latitude": 59.9398, "longitude": 30.3146 },
  "end_point":   { "latitude": 59.9290, "longitude": 30.3626 },
  "price": 1450,
  "issued_at": "2026-08-24T12:00:00Z",
  "some_future_field": true
}`

func message(offset int64, body string) model.Message {
	return model.Message{
		Topic:     commandsTopic,
		Partition: 2,
		Offset:    offset,
		Key:       []byte("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		Value:     []byte(body),
		Headers:   []model.Header{{Key: "content-type", Value: "application/json"}},
	}
}

func headers(msg model.Message) map[string]string {
	out := make(map[string]string, len(msg.Headers))
	for _, h := range msg.Headers {
		out[h.Key] = h.Value
	}

	return out
}

func TestHandle_ValidCommandCreatesTrip(t *testing.T) {
	f := newFixture(t)

	f.uc.EXPECT().CreateFromCommand(gomock.Any(), uuid.MustParse("3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73"), gomock.Any()).
		DoAndReturn(func(_ context.Context, _ uuid.UUID, in model.CreateTripInput) (trip.Trip, error) {
			require.Equal(t, "5cb72c04-7650-45c9-a79b-bcdba0631e0c", in.UserID.String())
			require.Equal(t, "8860b315-ec86-42eb-a17c-7c163d721ff5", in.DriverID.String())
			require.Equal(t, trip.Point{Latitude: 59.9398, Longitude: 30.3146}, in.Start)
			require.Equal(t, trip.Point{Latitude: 59.929, Longitude: 30.3626}, in.End)
			require.Equal(t, int64(1450), in.Price)

			return trip.Trip{ID: uuid.New()}, nil
		})
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultOK)

	require.NoError(t, f.h.Handle(context.Background(), message(10, validBody)))
}

// Повторная доставка того же command_id: поездка не создаётся (это решает
// usecase по processed_commands), в DLQ не уходит, оффсет коммитится.
func TestHandle_DuplicateIsNotAnError(t *testing.T) {
	f := newFixture(t)

	f.uc.EXPECT().CreateFromCommand(gomock.Any(), gomock.Any(), gomock.Any()).
		Return(trip.Trip{}, trip.ErrCommandProcessed)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDuplicate)
	// DLQ не вызывается: ожиданий нет.

	require.NoError(t, f.h.Handle(context.Background(), message(11, validBody)))
}

func TestHandle_BrokenMessageGoesToDLQWithHeaders(t *testing.T) {
	f := newFixture(t)
	msg := message(42, `{"command_id": "not json`)

	var sent model.Message
	f.dlq.EXPECT().Produce(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, m model.Message) error {
			sent = m
			return nil
		})
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)

	require.NoError(t, f.h.Handle(context.Background(), msg), "message in DLQ is handled: its offset must be committed")

	// Сообщение уезжает как есть.
	require.Equal(t, dlqTopic, sent.Topic)
	require.Equal(t, msg.Key, sent.Key)
	require.Equal(t, msg.Value, sent.Value)

	h := headers(sent)
	require.Equal(t, "application/json", h["content-type"], "original headers are kept")
	require.Equal(t, tripcommands.ReasonInvalidMessage, h["dlq.reason"])
	require.NotEmpty(t, h["dlq.error"])
	require.Equal(t, commandsTopic, h["dlq.original_topic"])
	require.Equal(t, "2", h["dlq.original_partition"])
	require.Equal(t, "42", h["dlq.original_offset"])
	require.Equal(t, "2026-12-07T12:00:00Z", h["dlq.occurred_at"])
}

// Битое сообщение не блокирует обработку следующих: оно обработано (ушло в
// DLQ), и следующее за ним валидное создаёт поездку.
func TestHandle_BrokenMessageDoesNotBlockNext(t *testing.T) {
	f := newFixture(t)

	gomock.InOrder(
		f.dlq.EXPECT().Produce(gomock.Any(), gomock.Any()).Return(nil),
		f.uc.EXPECT().CreateFromCommand(gomock.Any(), gomock.Any(), gomock.Any()).Return(trip.Trip{ID: uuid.New()}, nil),
	)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultOK)

	require.NoError(t, f.h.Handle(context.Background(), message(1, `garbage`)))
	require.NoError(t, f.h.Handle(context.Background(), message(2, validBody)))
}

func TestHandle_InvalidShapeGoesToDLQ(t *testing.T) {
	cases := map[string]string{
		"not an object":        `[1, 2, 3]`,
		"null":                 `null`,
		"missing command_id":   `{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c"}`,
		"command_id not uuid":  withChange(`"3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73"`, `"abc"`),
		"price is a string":    withChange(`"price": 1450`, `"price": "1450"`),
		"price is fractional":  withChange(`"price": 1450`, `"price": 14.5`),
		"price is null":        withChange(`"price": 1450`, `"price": null`),
		"start_point missing":  withChange(`"start_point": { "latitude": 59.9398, "longitude": 30.3146 },`, ``),
		"latitude missing":     withChange(`"latitude": 59.9398, `, ``),
		"bad issued_at":        withChange(`"2026-08-24T12:00:00Z"`, `"yesterday"`),
		"issued_at offset 60":  withChange(`"2026-08-24T12:00:00Z"`, `"2026-08-24T12:00:00+03:60"`),
		"issued_at offset 24h": withChange(`"2026-08-24T12:00:00Z"`, `"2026-08-24T12:00:00+24:00"`),
		"wrong case key":       withChange(`"price": 1450`, `"Price": 1450`),
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)

			var sent model.Message
			f.dlq.EXPECT().Produce(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, m model.Message) error {
					sent = m
					return nil
				})
			f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)

			require.NoError(t, f.h.Handle(context.Background(), message(1, body)))
			require.Equal(t, tripcommands.ReasonInvalidMessage, headers(sent)["dlq.reason"])
		})
	}
}

func TestHandle_UsecaseErrorsGoToDLQ(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{name: "domain validation", err: &trip.ValidationError{Field: "price", Reason: "must not be negative"}, reason: tripcommands.ReasonValidationFailed},
		{name: "driver busy", err: trip.ErrDriverBusy, reason: tripcommands.ReasonDriverBusy},
		{name: "db failure", err: errors.New("connection refused"), reason: tripcommands.ReasonProcessingFailed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)

			var sent model.Message
			f.uc.EXPECT().CreateFromCommand(gomock.Any(), gomock.Any(), gomock.Any()).Return(trip.Trip{}, tc.err)
			f.dlq.EXPECT().Produce(gomock.Any(), gomock.Any()).
				DoAndReturn(func(_ context.Context, m model.Message) error {
					sent = m
					return nil
				})
			f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)

			require.NoError(t, f.h.Handle(context.Background(), message(1, validBody)))
			require.Equal(t, tc.reason, headers(sent)["dlq.reason"])
			require.Equal(t, tc.err.Error(), headers(sent)["dlq.error"])
		})
	}
}

// Если сообщение не удалось положить даже в DLQ, обработчик возвращает ошибку:
// оффсет не коммитится, сообщение придёт снова, а не потеряется.
func TestHandle_DLQFailureIsReturned(t *testing.T) {
	f := newFixture(t)

	f.dlq.EXPECT().Produce(gomock.Any(), gomock.Any()).Return(errors.New("broker is down"))

	require.Error(t, f.h.Handle(context.Background(), message(1, `garbage`)))
}

// Сервис останавливается посреди обработки: сообщение не виновато, в DLQ его не
// кладём, а возвращаем ошибку, чтобы оффсет не закоммитился.
func TestHandle_ShutdownDoesNotSendToDLQ(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())

	f.uc.EXPECT().CreateFromCommand(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, uuid.UUID, model.CreateTripInput) (trip.Trip, error) {
			cancel()
			return trip.Trip{}, context.Canceled
		})

	require.Error(t, f.h.Handle(ctx, message(1, validBody)))
}

// withChange - validBody с одной заменой.
func withChange(old, replacement string) string {
	s := validBody
	if !strings.Contains(s, old) {
		panic("substring not found: " + old)
	}

	return strings.Replace(s, old, replacement, 1)
}
