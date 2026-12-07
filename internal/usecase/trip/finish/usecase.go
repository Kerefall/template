// Package finish - сценарий «завершить поездку».
package finish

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
	events  eventPublisher
	streams tripStreams
	log     *slog.Logger
	now     func() time.Time
}

func New(
	repo tripRepository,
	tx txManager,
	metrics metrics,
	events eventPublisher,
	streams tripStreams,
	log *slog.Logger,
	now func() time.Time,
) *UseCase {
	return &UseCase{repo: repo, tx: tx, metrics: metrics, events: events, streams: streams, log: log, now: now}
}

// Finish завершает поездку. Строка блокируется на время транзакции, поэтому
// при двух одновременных вызовах второй увидит уже завершённую поездку
// и получит trip.ErrTripCompleted.
//
// После коммита публикуется TripCompletedEvent. Ошибка публикации не откатывает
// завершённую поездку и не возвращается вызывающему: она пишется в лог уровнем
// Error, а publisher учитывает её в метрике. Событие в этом случае теряется
// (это закрывает transactional outbox в работе 5).
func (u *UseCase) Finish(ctx context.Context, id uuid.UUID) (trip.Trip, error) {
	var finished trip.Trip

	err := u.tx.Do(ctx, func(ctx context.Context) error {
		t, err := u.repo.GetForUpdate(ctx, id)
		if err != nil {
			return err
		}

		if err := t.Finish(u.now()); err != nil {
			return err
		}

		if err := u.repo.Update(ctx, t); err != nil {
			return err
		}

		if err := u.repo.AddStatusHistory(ctx, model.StatusChange{
			TripID: t.ID,
			From:   trip.StatusActive,
			To:     trip.StatusCompleted,
			Reason: "trip finished",
		}); err != nil {
			return err
		}

		finished = t

		return nil
	})
	if err != nil {
		return trip.Trip{}, fmt.Errorf("finish trip: %w", err)
	}

	u.metrics.TripCompleted(ctx)
	u.log.InfoContext(ctx, "trip completed", "trip_id", finished.ID.String())

	// Координат больше не будет: потоки WatchTripPositions закрываются.
	u.streams.CloseTrip(finished.ID)
	u.publish(ctx, finished)

	return finished, nil
}

// publish отправляет событие о завершении. Контекст берётся без отмены: если
// клиент уже отключился, событие всё равно должно уйти. Таймаут публикации
// задаёт сам publisher.
func (u *UseCase) publish(ctx context.Context, t trip.Trip) {
	event := model.TripCompletedEvent{
		EventID:    uuid.New(),
		Trip:       t,
		OccurredAt: u.now(),
	}

	if err := u.events.PublishTripCompleted(context.WithoutCancel(ctx), event); err != nil {
		u.log.ErrorContext(ctx, "trip completed event was not published, event is lost",
			"trip_id", t.ID.String(),
			"event_id", event.EventID.String(),
			"error", err,
		)
	}
}
