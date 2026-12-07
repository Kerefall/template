// Package tripevents - публикация TripCompletedEvent в trip.events.v1
// (формат - contracts/events/README.md).
package tripevents

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Kerefall/template/internal/model"
)

const (
	// EventTypeTripCompleted - значение event_type в теле и в заголовке.
	EventTypeTripCompleted = "trip.completed"

	HeaderEventType   = "event_type"
	HeaderEventID     = "event_id"
	HeaderContentType = "content-type"
	contentTypeJSON   = "application/json"
)

// tripCompletedPayload - тело события. Время - RFC 3339 в UTC, деньги - целые рубли.
type tripCompletedPayload struct {
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     string    `json:"trip_id"`
	UserID     string    `json:"user_id"`
	DriverID   string    `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Publisher struct {
	producer producer
	metrics  metrics
	topic    string
}

func New(producer producer, metrics metrics, topic string) *Publisher {
	return &Publisher{producer: producer, metrics: metrics, topic: topic}
}

// PublishTripCompleted публикует событие о завершении поездки. Ключ - trip_id:
// все события одной поездки попадают в одну партицию и читаются по порядку.
// Результат учитывается в tripgo.events.published{event_type, result}.
func (p *Publisher) PublishTripCompleted(ctx context.Context, e model.TripCompletedEvent) error {
	msg, err := p.message(e)
	if err == nil {
		err = p.producer.Produce(ctx, msg)
	}

	p.metrics.EventPublished(ctx, EventTypeTripCompleted, err == nil)
	if err != nil {
		return fmt.Errorf("publish %s event: %w", EventTypeTripCompleted, err)
	}

	return nil
}

func (p *Publisher) message(e model.TripCompletedEvent) (model.Message, error) {
	if e.Trip.FinishedAt == nil {
		return model.Message{}, fmt.Errorf("trip %s is not finished", e.Trip.ID)
	}

	eventID := e.EventID.String()
	body, err := json.Marshal(tripCompletedPayload{
		EventID:    eventID,
		EventType:  EventTypeTripCompleted,
		TripID:     e.Trip.ID.String(),
		UserID:     e.Trip.UserID.String(),
		DriverID:   e.Trip.DriverID.String(),
		Price:      e.Trip.Price,
		StartedAt:  e.Trip.StartedAt.UTC(),
		FinishedAt: e.Trip.FinishedAt.UTC(),
		OccurredAt: e.OccurredAt.UTC(),
	})
	if err != nil {
		return model.Message{}, fmt.Errorf("marshal event: %w", err)
	}

	return model.Message{
		Topic: p.topic,
		Key:   []byte(e.Trip.ID.String()),
		Value: body,
		Headers: []model.Header{
			{Key: HeaderEventType, Value: EventTypeTripCompleted},
			{Key: HeaderEventID, Value: eventID},
			{Key: HeaderContentType, Value: contentTypeJSON},
		},
	}, nil
}
