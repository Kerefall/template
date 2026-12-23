package create_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/model"
	"github.com/Kerefall/template/internal/usecase/trip/create"
)

const keyTTL = 24 * time.Hour

var fixedNow = time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)

type fixture struct {
	repo    *MocktripRepository
	keys    *MockidempotencyRepository
	tx      *MocktxManager
	metrics *Mockmetrics
	uc      *create.UseCase
}

func newFixture(t *testing.T) fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := fixture{
		repo:    NewMocktripRepository(ctrl),
		keys:    NewMockidempotencyRepository(ctrl),
		tx:      NewMocktxManager(ctrl),
		metrics: NewMockmetrics(ctrl),
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	f.uc = create.New(f.repo, f.keys, f.tx, f.metrics, log, func() time.Time { return fixedNow }, keyTTL)

	return f
}

// runInTx заставляет мок менеджера транзакций просто вызвать переданную функцию.
func (f fixture) runInTx() {
	f.tx.EXPECT().
		Do(gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		})
}

func validInput() model.CreateTripInput {
	return model.CreateTripInput{
		UserID:   uuid.New(),
		DriverID: uuid.New(),
		Start:    trip.Point{Latitude: 59.9398, Longitude: 30.3146},
		End:      trip.Point{Latitude: 59.929, Longitude: 30.3626},
		Price:    1450,
	}
}

func TestCreate_Success(t *testing.T) {
	f := newFixture(t)
	in := validInput()

	var saved trip.Trip
	f.runInTx()
	f.repo.EXPECT().Save(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, tr trip.Trip) error {
			saved = tr
			return nil
		})
	f.repo.EXPECT().AddStatusHistory(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, change model.StatusChange) error {
			require.Equal(t, saved.ID, change.TripID)
			require.Empty(t, change.From)
			require.Equal(t, trip.StatusActive, change.To)
			return nil
		})
	f.metrics.EXPECT().TripCreated(gomock.Any())

	got, err := f.uc.Create(context.Background(), in)

	require.NoError(t, err)
	require.False(t, got.Replayed)
	require.Equal(t, saved, got.Trip)
	require.NotEqual(t, uuid.Nil, got.Trip.ID)
	require.Equal(t, trip.StatusActive, got.Trip.Status)
	require.Equal(t, in.DriverID, got.Trip.DriverID)
	require.Equal(t, fixedNow, got.Trip.StartedAt)
}

func TestCreate_DriverBusy(t *testing.T) {
	f := newFixture(t)

	f.runInTx()
	f.repo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(trip.ErrDriverBusy)
	// История не пишется, метрика не растёт.

	_, err := f.uc.Create(context.Background(), validInput())

	require.ErrorIs(t, err, trip.ErrDriverBusy)
}

func TestCreate_InvalidInput(t *testing.T) {
	f := newFixture(t)
	in := validInput()
	in.Price = -1

	// Ни транзакция, ни репозиторий не вызываются: ожидания в моках не заданы.
	_, err := f.uc.Create(context.Background(), in)

	var validationErr *trip.ValidationError
	require.ErrorAs(t, err, &validationErr)
	require.Equal(t, "price", validationErr.Field)
}

func TestCreate_HistoryErrorFailsWholeTx(t *testing.T) {
	f := newFixture(t)
	boom := errors.New("insert history failed")

	f.runInTx()
	f.repo.EXPECT().Save(gomock.Any(), gomock.Any()).Return(nil)
	f.repo.EXPECT().AddStatusHistory(gomock.Any(), gomock.Any()).Return(boom)

	_, err := f.uc.Create(context.Background(), validInput())

	require.ErrorIs(t, err, boom)
}

func inputWithKey() model.CreateTripInput {
	in := validInput()
	key := uuid.New()
	in.IdempotencyKey = &key

	return in
}

// firstTrip - поездка, которую по этим же данным создал первый запрос.
func firstTrip(t *testing.T, in model.CreateTripInput) trip.Trip {
	t.Helper()

	first, err := trip.New(uuid.New(), in.UserID, in.DriverID, in.Start, in.End, in.Price, fixedNow.Add(-time.Minute))
	require.NoError(t, err)

	return first
}

func TestCreate_NewIdempotencyKey(t *testing.T) {
	f := newFixture(t)
	in := inputWithKey()

	var claimed model.IdempotencyKey
	f.runInTx()
	claim := f.keys.EXPECT().Claim(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, key model.IdempotencyKey) (uuid.UUID, error) {
			claimed = key
			return key.TripID, nil
		})
	// Ключ занимаем до вставки поездки, иначе повтор получил бы driver_busy.
	save := f.repo.EXPECT().Save(gomock.Any(), gomock.Any()).After(claim)
	f.repo.EXPECT().AddStatusHistory(gomock.Any(), gomock.Any()).After(save)
	f.metrics.EXPECT().TripCreated(gomock.Any())

	got, err := f.uc.Create(context.Background(), in)

	require.NoError(t, err)
	require.False(t, got.Replayed)
	require.Equal(t, model.IdempotencyKey{
		Key:       *in.IdempotencyKey,
		TripID:    got.Trip.ID,
		CreatedAt: fixedNow,
		ExpiresAt: fixedNow.Add(keyTTL),
	}, claimed)
}

func TestCreate_ReplayReturnsFirstTrip(t *testing.T) {
	f := newFixture(t)
	in := inputWithKey()
	first := firstTrip(t, in)
	// Между запросами поездку успели завершить: это всё ещё та же поездка.
	require.NoError(t, first.Finish(fixedNow))

	f.runInTx()
	f.keys.EXPECT().Claim(gomock.Any(), gomock.Any()).Return(first.ID, nil)
	f.repo.EXPECT().Get(gomock.Any(), first.ID).Return(first, nil)
	// Save, история и метрика не вызываются: ожидания в моках не заданы.

	got, err := f.uc.Create(context.Background(), in)

	require.NoError(t, err)
	require.True(t, got.Replayed)
	require.Equal(t, first, got.Trip)
}

func TestCreate_SameKeyOtherBody(t *testing.T) {
	f := newFixture(t)
	in := inputWithKey()
	first := firstTrip(t, in)
	in.Price++

	f.runInTx()
	f.keys.EXPECT().Claim(gomock.Any(), gomock.Any()).Return(first.ID, nil)
	f.repo.EXPECT().Get(gomock.Any(), first.ID).Return(first, nil)

	_, err := f.uc.Create(context.Background(), in)

	require.ErrorIs(t, err, trip.ErrIdempotencyConflict)
}

func TestCreate_IdempotencyRepositoryErrors(t *testing.T) {
	boom := errors.New("connection lost")

	t.Run("claim", func(t *testing.T) {
		f := newFixture(t)
		f.runInTx()
		f.keys.EXPECT().Claim(gomock.Any(), gomock.Any()).Return(uuid.Nil, boom)

		_, err := f.uc.Create(context.Background(), inputWithKey())

		require.ErrorIs(t, err, boom)
	})

	t.Run("get first trip", func(t *testing.T) {
		f := newFixture(t)
		f.runInTx()
		f.keys.EXPECT().Claim(gomock.Any(), gomock.Any()).Return(uuid.New(), nil)
		f.repo.EXPECT().Get(gomock.Any(), gomock.Any()).Return(trip.Trip{}, boom)

		_, err := f.uc.Create(context.Background(), inputWithKey())

		require.ErrorIs(t, err, boom)
	})
}
