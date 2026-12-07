// Package watch - сценарий «подписаться на координаты поездки».
package watch

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

type UseCase struct {
	repo tripRepository
	hub  hub
}

func New(repo tripRepository, hub hub) *UseCase {
	return &UseCase{repo: repo, hub: hub}
}

// Watch подписывает на координаты активной поездки. Нет поездки -
// trip.ErrTripNotFound, поездка уже завершена - trip.ErrTripCompleted.
//
// Сначала подписка, потом проверка статуса: если поездку завершат между ними,
// подписка уже будет в хабе и закроется вместе с поездкой, а если раньше -
// проверка увидит completed. Поток не может повиснуть на завершённой поездке.
func (u *UseCase) Watch(ctx context.Context, tripID uuid.UUID) (*streams.Subscription, error) {
	sub, err := u.hub.Subscribe(tripID)
	if err != nil {
		return nil, fmt.Errorf("subscribe to trip positions: %w", err)
	}

	t, err := u.repo.Get(ctx, tripID)
	if err != nil {
		sub.Unsubscribe()
		return nil, err
	}
	if t.Status != trip.StatusActive {
		sub.Unsubscribe()
		return nil, trip.ErrTripCompleted
	}

	return sub, nil
}
