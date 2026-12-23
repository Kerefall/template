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
	keys    idempotencyRepository
	tx      txManager
	metrics metrics
	log     *slog.Logger
	now     func() time.Time
	keyTTL  time.Duration
}

// New собирает сценарий. keyTTL - сколько живёт ключ идемпотентности.
func New(
	repo tripRepository,
	keys idempotencyRepository,
	tx txManager,
	metrics metrics,
	log *slog.Logger,
	now func() time.Time,
	keyTTL time.Duration,
) *UseCase {
	return &UseCase{repo: repo, keys: keys, tx: tx, metrics: metrics, log: log, now: now, keyTTL: keyTTL}
}

// Create создаёт активную поездку. Ключ идемпотентности (если он передан),
// поездка и запись в журнале статусов сохраняются в одной транзакции.
//
// Если ключ уже занят, новая поездка не создаётся: при том же теле запроса
// возвращается первая поездка (Replayed), при другом - trip.ErrIdempotencyConflict.
func (u *UseCase) Create(ctx context.Context, in model.CreateTripInput) (model.CreateTripResult, error) {
	t, err := trip.New(uuid.New(), in.UserID, in.DriverID, in.Start, in.End, in.Price, u.now())
	if err != nil {
		return model.CreateTripResult{}, err
	}

	result := model.CreateTripResult{Trip: t}

	err = u.tx.Do(ctx, func(ctx context.Context) error {
		if in.IdempotencyKey != nil {
			// Ключ занимаем до вставки поездки: иначе повтор упёрся бы в
			// уникальный индекс водителя и получил driver_busy.
			ownerID, err := u.keys.Claim(ctx, model.IdempotencyKey{
				Key:       *in.IdempotencyKey,
				TripID:    t.ID,
				CreatedAt: t.CreatedAt,
				ExpiresAt: t.CreatedAt.Add(u.keyTTL),
			})
			if err != nil {
				return err
			}

			if ownerID != t.ID {
				result, err = u.replay(ctx, ownerID, t)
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
		return model.CreateTripResult{}, fmt.Errorf("create trip: %w", err)
	}

	if result.Replayed {
		return result, nil
	}

	u.metrics.TripCreated(ctx)
	u.log.InfoContext(ctx, "trip created", "trip_id", t.ID.String(), "driver_id", t.DriverID.String())

	return result, nil
}

// replay отвечает на повтор: возвращает поездку, созданную первым запросом,
// если повторный запрос просит то же самое.
func (u *UseCase) replay(ctx context.Context, firstID uuid.UUID, requested trip.Trip) (model.CreateTripResult, error) {
	first, err := u.repo.Get(ctx, firstID)
	if err != nil {
		return model.CreateTripResult{}, fmt.Errorf("get trip by idempotency key: %w", err)
	}

	if !first.SameOrder(requested) {
		return model.CreateTripResult{}, trip.ErrIdempotencyConflict
	}

	return model.CreateTripResult{Trip: first, Replayed: true}, nil
}
