//go:build integration

package idempotency_test

import (
	"context"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/infra/postgres/transaction"
	"github.com/Kerefall/template/internal/model"
	"github.com/Kerefall/template/internal/repository/idempotency"
	triprepo "github.com/Kerefall/template/internal/repository/trip"
	"github.com/Kerefall/template/internal/usecase/trip/create"
)

type noMetrics struct{}

func (noMetrics) TripCreated(context.Context) {}

type fixture struct {
	pool *pgxpool.Pool
	keys *idempotency.Repository
	uc   *create.UseCase
	// now - время, которое видит сценарий. Менять между вызовами Create.
	now time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Fatal("DATABASE_URL is not set: run `tripgoctl environment start`, load .env and apply migrations with `make migrate`")
	}
	pool, err := pgxpool.New(context.Background(), url)
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	log := slog.New(slog.DiscardHandler)
	f := &fixture{pool: pool, keys: idempotency.New(pool), now: time.Now().UTC().Truncate(time.Microsecond)}
	f.uc = create.New(triprepo.New(pool), f.keys, transaction.NewManager(pool, log), noMetrics{}, log,
		func() time.Time { return f.now }, time.Hour)

	return f
}

// newInput - запрос нового водителя с новым ключом. Поездки водителя (а с ними
// каскадом и ключи) удаляются после теста.
func (f *fixture) newInput(t *testing.T) model.CreateTripInput {
	t.Helper()

	key, driver := uuid.New(), uuid.New()
	t.Cleanup(func() {
		_, err := f.pool.Exec(context.Background(), `DELETE FROM trips WHERE driver_id = $1`, driver)
		require.NoError(t, err)
	})
	point := trip.Point{Latitude: 59.9398, Longitude: 30.3146}

	return model.CreateTripInput{
		UserID: uuid.New(), DriverID: driver, Start: point, End: point, Price: 1450, IdempotencyKey: &key,
	}
}

func (f *fixture) count(t *testing.T, query string, arg uuid.UUID) int {
	t.Helper()

	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), query, arg).Scan(&n))

	return n
}

func TestReplayAndConflict(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	in := f.newInput(t)

	first, err := f.uc.Create(ctx, in)
	require.NoError(t, err)
	require.False(t, first.Replayed)

	second, err := f.uc.Create(ctx, in)
	require.NoError(t, err)
	require.True(t, second.Replayed)
	require.Equal(t, first.Trip, second.Trip)

	in.Price++
	_, err = f.uc.Create(ctx, in)
	require.ErrorIs(t, err, trip.ErrIdempotencyConflict)

	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM trips WHERE driver_id = $1`, in.DriverID))
}

// Из параллельных запросов с одним ключом поездку создаёт один, остальные
// получают её же, а не driver_busy.
func TestConcurrentRequestsCreateOneTrip(t *testing.T) {
	f := newFixture(t)
	in := f.newInput(t)

	const requests = 20
	results := make([]model.CreateTripResult, requests)
	errs := make([]error, requests)

	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() { results[i], errs[i] = f.uc.Create(context.Background(), in) })
	}
	wg.Wait()

	created := 0
	for i := range requests {
		require.NoError(t, errs[i])
		require.Equal(t, results[0].Trip.ID, results[i].Trip.ID)
		if !results[i].Replayed {
			created++
		}
	}
	require.Equal(t, 1, created)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM trips WHERE driver_id = $1`, in.DriverID))
}

// Неудачное создание ключ не занимает: транзакция откатывается целиком.
func TestFailedCreateReleasesKey(t *testing.T) {
	f := newFixture(t)
	in := f.newInput(t)

	busy := in
	busy.IdempotencyKey = nil
	_, err := f.uc.Create(context.Background(), busy)
	require.NoError(t, err)

	_, err = f.uc.Create(context.Background(), in)
	require.ErrorIs(t, err, trip.ErrDriverBusy)
	require.Zero(t, f.count(t, `SELECT count(*) FROM idempotency_keys WHERE key = $1`, *in.IdempotencyKey))
}

func TestExpiredKeyCanBeReused(t *testing.T) {
	f := newFixture(t)
	in := f.newInput(t)

	first, err := f.uc.Create(context.Background(), in)
	require.NoError(t, err)

	// Срок ключа истёк, а водитель уже другой: это новый запрос, а не конфликт.
	f.now = f.now.Add(time.Hour)
	other := f.newInput(t)
	other.IdempotencyKey = in.IdempotencyKey

	second, err := f.uc.Create(context.Background(), other)
	require.NoError(t, err)
	require.False(t, second.Replayed)
	require.NotEqual(t, first.Trip.ID, second.Trip.ID)
}

func TestDeleteExpired(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	keyExists := `SELECT count(*) FROM idempotency_keys WHERE key = $1`

	// Время в прошлом, чтобы не задеть ключи других тестов.
	f.now = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	in := f.newInput(t)
	_, err := f.uc.Create(ctx, in)
	require.NoError(t, err)

	_, err = f.keys.DeleteExpired(ctx, f.now.Add(time.Hour-time.Second))
	require.NoError(t, err)
	require.Equal(t, 1, f.count(t, keyExists, *in.IdempotencyKey), "live key must stay")

	_, err = f.keys.DeleteExpired(ctx, f.now.Add(time.Hour))
	require.NoError(t, err)
	require.Zero(t, f.count(t, keyExists, *in.IdempotencyKey))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM trips WHERE driver_id = $1`, in.DriverID), "trip must stay")
}
