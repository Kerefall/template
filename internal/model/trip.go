// Package model - структуры, которые передаются между слоями.
package model

import (
	"time"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
)

// CreateTripInput - данные для создания поездки, уже разобранные транспортом.
type CreateTripInput struct {
	UserID   uuid.UUID
	DriverID uuid.UUID
	Start    trip.Point
	End      trip.Point
	Price    int64
	// IdempotencyKey - ключ от клиента, nil, если заголовка не было.
	IdempotencyKey *uuid.UUID
}

// CreateTripResult - итог создания. Replayed означает, что запрос повторный и
// Trip создана раньше.
type CreateTripResult struct {
	Trip     trip.Trip
	Replayed bool
}

// IdempotencyKey - ключ, занятый поездкой на время от CreatedAt до ExpiresAt.
type IdempotencyKey struct {
	Key       uuid.UUID
	TripID    uuid.UUID
	CreatedAt time.Time
	ExpiresAt time.Time
}

// StatusChange - запись журнала переходов статуса. From пустой при создании.
type StatusChange struct {
	TripID uuid.UUID
	From   trip.Status
	To     trip.Status
	Reason string
}
