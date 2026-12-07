//go:build integration

package trip_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/Kerefall/template/internal/infra/postgres/transaction"
	repo "github.com/Kerefall/template/internal/repository/trip"
)

// command_id пишется раньше поездки (FK отложенный), повторная вставка того же
// command_id не ошибка, а false.
func TestMarkCommandProcessed(t *testing.T) {
	pool := newPool(t)
	r := repo.New(pool)
	tx := transaction.NewManager(pool)
	ctx := context.Background()
	tr := newTrip(t, pool)
	commandID := uuid.New()

	err := tx.Do(ctx, func(ctx context.Context) error {
		inserted, err := r.MarkCommandProcessed(ctx, commandID, tr.ID)
		require.NoError(t, err)
		require.True(t, inserted)

		return r.Save(ctx, tr)
	})
	require.NoError(t, err)

	inserted, err := r.MarkCommandProcessed(ctx, commandID, tr.ID)
	require.NoError(t, err)
	require.False(t, inserted, "second delivery of the same command_id is detected")
}

// Отложенный внешний ключ всё равно проверяется: команда без поездки не коммитится.
func TestMarkCommandProcessed_RequiresTripOnCommit(t *testing.T) {
	pool := newPool(t)
	r := repo.New(pool)
	tx := transaction.NewManager(pool)

	err := tx.Do(context.Background(), func(ctx context.Context) error {
		_, err := r.MarkCommandProcessed(ctx, uuid.New(), uuid.New())
		return err
	})

	require.Error(t, err)
}
