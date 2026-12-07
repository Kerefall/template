//go:build integration

package kafka_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Kerefall/template/internal/consumer/tripcommands"
	"github.com/Kerefall/template/internal/infra/kafka"
	"github.com/Kerefall/template/internal/infra/postgres/transaction"
	"github.com/Kerefall/template/internal/model"
	triprepo "github.com/Kerefall/template/internal/repository/trip"
	createuc "github.com/Kerefall/template/internal/usecase/trip/create"
)

// Интеграционный тест: команда, отправленная в реальный топик, приводит к
// появлению поездки в БД. Нужны окружение из `tripgoctl environment start`
// (DATABASE_URL, BROKER_BROKERS в окружении) и накатанные миграции.
//
// Тест читает тот же топик trip.commands.v1, что и сервис, но своей
// consumer-группой, поэтому не мешает запущенному сервису.

type noopMetrics struct{}

func (noopMetrics) TripCreated(context.Context)             {}
func (noopMetrics) CommandConsumed(context.Context, string) {}

// onlyKey пропускает к обработчику только сообщения теста: новая consumer-группа
// читает топик с начала, а чужие команды тест обрабатывать не должен.
type onlyKey struct {
	key  string
	next kafka.Handler
}

func (h onlyKey) Handle(ctx context.Context, msg model.Message) error {
	if string(msg.Key) != h.key {
		return nil
	}

	return h.next.Handle(ctx, msg)
}

func env(t *testing.T, key, def string) string {
	t.Helper()

	if v := os.Getenv(key); v != "" {
		return v
	}
	if def == "" {
		t.Fatalf("%s is not set: run `tripgoctl environment start` and load .env", key)
	}

	return def
}

func TestCommandFromTopicCreatesTrip(t *testing.T) {
	ctx := context.Background()
	brokers := strings.Split(env(t, "BROKER_BROKERS", ""), ",")
	topic := env(t, "TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	dlqTopic := env(t, "TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq")

	pool, err := pgxpool.New(ctx, env(t, "DATABASE_URL", ""))
	require.NoError(t, err)
	t.Cleanup(pool.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	now := func() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }

	producer, err := kafka.NewProducer(brokers, 5*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { producer.Close(context.Background()) })

	repo := triprepo.New(pool)
	create := createuc.New(repo, transaction.NewManager(pool), noopMetrics{}, log, now)
	handler := tripcommands.New(create, producer, noopMetrics{}, log, dlqTopic, 5*time.Second, now)
	commandID, driverID := uuid.New(), uuid.New()

	consumer, err := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:     brokers,
		Group:       "trip-service-it-" + uuid.NewString(),
		Topic:       topic,
		Concurrency: 2,
	}, onlyKey{key: driverID.String(), next: handler}, log)
	require.NoError(t, err)

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM trips WHERE driver_id = $1`, driverID)
	})

	body := fmt.Sprintf(`{
		"command_id": %q, "user_id": %q, "driver_id": %q,
		"start_point": {"latitude": 59.9398, "longitude": 30.3146},
		"end_point": {"latitude": 59.9290, "longitude": 30.3626},
		"price": 1450, "issued_at": %q}`,
		commandID, uuid.New(), driverID, time.Now().UTC().Format(time.RFC3339))

	// Одна и та же команда дважды: поездка должна появиться одна.
	for range 2 {
		require.NoError(t, producer.Produce(ctx, model.Message{
			Topic:   topic,
			Key:     []byte(driverID.String()),
			Value:   []byte(body),
			Headers: []model.Header{{Key: "content-type", Value: "application/json"}},
		}))
	}

	consumer.Start()
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, consumer.Stop(stopCtx))
	})

	require.Eventually(t, func() bool {
		var processed int
		err := pool.QueryRow(ctx, `SELECT count(*) FROM processed_commands WHERE command_id = $1`, commandID).Scan(&processed)
		return err == nil && processed == 1
	}, 60*time.Second, 200*time.Millisecond, "command was not processed")

	// Дубль обработан после оригинала: даём ему время дойти и проверяем, что
	// поездка по-прежнему одна.
	require.Eventually(t, func() bool { return consumer.Lag() == 0 }, 30*time.Second, 200*time.Millisecond)

	var trips int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM trips WHERE driver_id = $1`, driverID).Scan(&trips))
	require.Equal(t, 1, trips)
}
