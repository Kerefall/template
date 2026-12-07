package watch_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	streams "github.com/Kerefall/template/internal/stream/positions"
	"github.com/Kerefall/template/internal/usecase/position/watch"
)

func setup(t *testing.T) (*watch.UseCase, *MocktripRepository, *streams.Hub) {
	t.Helper()

	repo := NewMocktripRepository(gomock.NewController(t))
	hub, err := streams.New(4)
	require.NoError(t, err)

	return watch.New(repo, hub), repo, hub
}

func TestWatch_ActiveTrip(t *testing.T) {
	uc, repo, hub := setup(t)
	id := uuid.New()
	repo.EXPECT().Get(gomock.Any(), id).Return(trip.Trip{ID: id, Status: trip.StatusActive}, nil)

	sub, err := uc.Watch(context.Background(), id)
	require.NoError(t, err)
	defer sub.Unsubscribe()

	hub.Publish(position.Position{ID: 1, TripID: id})
	require.Equal(t, int64(1), (<-sub.C()).ID)
}

func TestWatch_NotFoundLeavesNoSubscription(t *testing.T) {
	uc, repo, hub := setup(t)
	repo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(trip.Trip{}, trip.ErrTripNotFound)

	_, err := uc.Watch(context.Background(), uuid.New())

	require.ErrorIs(t, err, trip.ErrTripNotFound)
	require.Zero(t, hub.Subscribers())
}

func TestWatch_CompletedTrip(t *testing.T) {
	uc, repo, hub := setup(t)
	repo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(trip.Trip{Status: trip.StatusCompleted}, nil)

	_, err := uc.Watch(context.Background(), uuid.New())

	require.ErrorIs(t, err, trip.ErrTripCompleted)
	require.Zero(t, hub.Subscribers())
}

// Поездку завершили, пока шла проверка статуса: подписка к этому моменту уже в
// хабе, поэтому закрывается вместе с поездкой и не висит.
func TestWatch_FinishedDuringCheck(t *testing.T) {
	uc, repo, hub := setup(t)
	id := uuid.New()
	repo.EXPECT().Get(gomock.Any(), id).
		DoAndReturn(func(context.Context, uuid.UUID) (trip.Trip, error) {
			hub.CloseTrip(id) // finish закоммитился и закрыл потоки
			return trip.Trip{ID: id, Status: trip.StatusActive}, nil
		})

	sub, err := uc.Watch(context.Background(), id)
	require.NoError(t, err)

	<-sub.Done()
	require.ErrorIs(t, sub.Err(), streams.ErrTripFinished)
}

func TestWatch_HubClosed(t *testing.T) {
	uc, _, hub := setup(t)
	hub.Close()

	_, err := uc.Watch(context.Background(), uuid.New())

	require.ErrorIs(t, err, streams.ErrHubClosed)
}
