//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package tripcommands

import (
	"context"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
)

type (
	usecase interface {
		CreateFromCommand(ctx context.Context, commandID uuid.UUID, in model.CreateTripInput) (trip.Trip, error)
	}

	// producer пишет сообщение в DLQ.
	producer interface {
		Produce(ctx context.Context, msg model.Message) error
	}

	metrics interface {
		CommandConsumed(ctx context.Context, result string)
	}
)
