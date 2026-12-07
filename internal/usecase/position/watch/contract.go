//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package watch

import (
	"context"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

type (
	tripRepository interface {
		Get(ctx context.Context, id uuid.UUID) (trip.Trip, error)
	}

	hub interface {
		Subscribe(tripID uuid.UUID) (*streams.Subscription, error)
	}
)
