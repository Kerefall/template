// Package idempotency - хранение ключей идемпотентности в PostgreSQL.
package idempotency

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Kerefall/template/internal/infra/postgres/transaction"
	"github.com/Kerefall/template/internal/model"
)

const table = "idempotency_keys"

var psql = squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar)

type Repository struct {
	pool *pgxpool.Pool
}

func New(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

func (r *Repository) db(ctx context.Context) transaction.Querier {
	return transaction.QuerierFromContext(ctx, r.pool)
}

// Claim занимает ключ за поездкой key.TripID и возвращает ID поездки, за которой
// ключ числится: свой, если ключ был свободен или просрочен, иначе чужой.
//
// Вызывать внутри транзакции, в которой создаётся поездка. Параллельный запрос
// с тем же ключом ждёт на INSERT, пока первая транзакция не закончится: после её
// COMMIT он увидит занятый ключ, после ROLLBACK займёт его сам.
func (r *Repository) Claim(ctx context.Context, key model.IdempotencyKey) (uuid.UUID, error) {
	query, args, err := psql.
		Insert(table).
		Columns("key", "trip_id", "created_at", "expires_at").
		Values(key.Key, key.TripID, key.CreatedAt, key.ExpiresAt).
		// Просроченный ключ, который ещё не удалён, занимаем заново.
		Suffix(`ON CONFLICT (key) DO UPDATE
			SET trip_id = EXCLUDED.trip_id, created_at = EXCLUDED.created_at, expires_at = EXCLUDED.expires_at
			WHERE idempotency_keys.expires_at <= EXCLUDED.created_at`).
		ToSql()
	if err != nil {
		return uuid.Nil, fmt.Errorf("build claim idempotency key: %w", err)
	}

	tag, err := r.db(ctx).Exec(ctx, query, args...)
	if err != nil {
		return uuid.Nil, fmt.Errorf("claim idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return key.TripID, nil
	}

	// Ключ занят. В READ COMMITTED новый запрос видит строку, которую
	// закоммитила параллельная транзакция.
	query, args, err = psql.
		Select("trip_id").
		From(table).
		Where(squirrel.Eq{"key": key.Key}).
		ToSql()
	if err != nil {
		return uuid.Nil, fmt.Errorf("build select idempotency key: %w", err)
	}

	var tripID uuid.UUID
	if err := r.db(ctx).QueryRow(ctx, query, args...).Scan(&tripID); err != nil {
		return uuid.Nil, fmt.Errorf("select idempotency key: %w", err)
	}

	return tripID, nil
}

// DeleteExpired удаляет ключи, срок которых истёк к моменту now.
func (r *Repository) DeleteExpired(ctx context.Context, now time.Time) (int64, error) {
	query, args, err := psql.
		Delete(table).
		Where(squirrel.LtOrEq{"expires_at": now}).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("build delete expired idempotency keys: %w", err)
	}

	tag, err := r.db(ctx).Exec(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("delete expired idempotency keys: %w", err)
	}

	return tag.RowsAffected(), nil
}
