package tripevents_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
	"github.com/Kerefall/template/internal/producer/tripevents"
)

const topic = "trip.events.v1"

func completedEvent() model.TripCompletedEvent {
	started := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	finished := started.Add(18 * time.Minute)

	return model.TripCompletedEvent{
		EventID: uuid.New(),
		Trip: trip.Trip{
			ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
			Price: 1450, Status: trip.StatusCompleted,
			StartedAt: started, FinishedAt: &finished,
		},
		OccurredAt: finished,
	}
}

func headers(msg model.Message) map[string]string {
	out := make(map[string]string, len(msg.Headers))
	for _, h := range msg.Headers {
		out[h.Key] = h.Value
	}

	return out
}

func TestPublishTripCompleted_Message(t *testing.T) {
	ctrl := gomock.NewController(t)
	producer := NewMockproducer(ctrl)
	metrics := NewMockmetrics(ctrl)
	e := completedEvent()

	var sent model.Message
	producer.EXPECT().Produce(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, msg model.Message) error {
			sent = msg
			return nil
		})
	metrics.EXPECT().EventPublished(gomock.Any(), "trip.completed", true)

	err := tripevents.New(producer, metrics, topic).PublishTripCompleted(context.Background(), e)
	require.NoError(t, err)

	// Топик и ключ: trip_id.
	require.Equal(t, topic, sent.Topic)
	require.Equal(t, e.Trip.ID.String(), string(sent.Key))

	// Заголовки; event_id в заголовке тот же, что в теле.
	h := headers(sent)
	require.Equal(t, "trip.completed", h["event_type"])
	require.Equal(t, e.EventID.String(), h["event_id"])
	require.Equal(t, "application/json", h["content-type"])

	// Тело по контракту contracts/events/README.md.
	var body map[string]any
	require.NoError(t, json.Unmarshal(sent.Value, &body))
	require.Equal(t, map[string]any{
		"event_id":    e.EventID.String(),
		"event_type":  "trip.completed",
		"trip_id":     e.Trip.ID.String(),
		"user_id":     e.Trip.UserID.String(),
		"driver_id":   e.Trip.DriverID.String(),
		"price":       float64(1450),
		"started_at":  "2026-08-24T12:00:00Z",
		"finished_at": "2026-08-24T12:18:00Z",
		"occurred_at": "2026-08-24T12:18:00Z",
	}, body)
}

func TestPublishTripCompleted_ErrorIsCounted(t *testing.T) {
	ctrl := gomock.NewController(t)
	producer := NewMockproducer(ctrl)
	metrics := NewMockmetrics(ctrl)
	boom := errors.New("broker is down")

	producer.EXPECT().Produce(gomock.Any(), gomock.Any()).Return(boom)
	metrics.EXPECT().EventPublished(gomock.Any(), "trip.completed", false)

	err := tripevents.New(producer, metrics, topic).PublishTripCompleted(context.Background(), completedEvent())

	require.ErrorIs(t, err, boom)
}

func TestPublishTripCompleted_NotFinishedTrip(t *testing.T) {
	ctrl := gomock.NewController(t)
	metrics := NewMockmetrics(ctrl)
	e := completedEvent()
	e.Trip.FinishedAt = nil

	metrics.EXPECT().EventPublished(gomock.Any(), "trip.completed", false)

	err := tripevents.New(NewMockproducer(ctrl), metrics, topic).PublishTripCompleted(context.Background(), e)

	require.Error(t, err)
}
