// Package create - сценарий «создать поездку».
package create

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
)

type UseCase struct {
	repo    tripRepository
	tx      txManager
	metrics metrics
	log     *slog.Logger
	now     func() time.Time
}

func New(repo tripRepository, tx txManager, metrics metrics, log *slog.Logger, now func() time.Time) *UseCase {
	return &UseCase{repo: repo, tx: tx, metrics: metrics, log: log, now: now}
}

// Create создаёт активную поездку. Поездка и запись в журнале статусов
// сохраняются в одной транзакции.
func (u *UseCase) Create(ctx context.Context, in model.CreateTripInput) (trip.Trip, error) {
	return u.create(ctx, in, nil)
}

// CreateFromCommand создаёт поездку по команде из брокера, идемпотентно по
// commandID. command_id записывается в processed_commands в той же транзакции,
// что и поездка, и раньше неё: если команда уже обработана, поездка не
// создаётся и возвращается trip.ErrCommandProcessed.
func (u *UseCase) CreateFromCommand(ctx context.Context, commandID uuid.UUID, in model.CreateTripInput) (trip.Trip, error) {
	if commandID == uuid.Nil {
		return trip.Trip{}, &trip.ValidationError{Field: "command_id", Reason: "must not be empty"}
	}

	return u.create(ctx, in, func(ctx context.Context, t trip.Trip) error {
		inserted, err := u.repo.MarkCommandProcessed(ctx, commandID, t.ID)
		if err != nil {
			return err
		}
		if !inserted {
			return trip.ErrCommandProcessed
		}

		return nil
	})
}

// create - общий путь обоих сценариев. before выполняется в транзакции до
// вставки поездки; его ошибка откатывает всю транзакцию.
func (u *UseCase) create(
	ctx context.Context,
	in model.CreateTripInput,
	before func(ctx context.Context, t trip.Trip) error,
) (trip.Trip, error) {
	t, err := trip.New(uuid.New(), in.UserID, in.DriverID, in.Start, in.End, in.Price, u.now())
	if err != nil {
		return trip.Trip{}, err
	}

	err = u.tx.Do(ctx, func(ctx context.Context) error {
		if before != nil {
			if err := before(ctx, t); err != nil {
				return err
			}
		}

		if err := u.repo.Save(ctx, t); err != nil {
			return err
		}

		return u.repo.AddStatusHistory(ctx, model.StatusChange{
			TripID: t.ID,
			To:     trip.StatusActive,
			Reason: "trip created",
		})
	})
	if err != nil {
		return trip.Trip{}, fmt.Errorf("create trip: %w", err)
	}

	u.metrics.TripCreated(ctx)
	u.log.InfoContext(ctx, "trip created", "trip_id", t.ID.String(), "driver_id", t.DriverID.String())

	return t, nil
}
