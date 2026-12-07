package trip

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// MarkCommandProcessed записывает command_id в processed_commands. Возвращает
// false, если такая команда уже есть: это повторная доставка. Вызывается внутри
// транзакции создания поездки: при параллельной вставке того же command_id
// второй запрос ждёт коммита первого и получает конфликт, а не дубль.
func (r *Repository) MarkCommandProcessed(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	query, args, err := psql.
		Insert("processed_commands").
		Columns("command_id", "trip_id").
		Values(commandID, tripID).
		Suffix("ON CONFLICT (command_id) DO NOTHING").
		ToSql()
	if err != nil {
		return false, fmt.Errorf("build insert processed command: %w", err)
	}

	tag, err := r.db(ctx).Exec(ctx, query, args...)
	if err != nil {
		return false, fmt.Errorf("insert processed command: %w", err)
	}

	return tag.RowsAffected() == 1, nil
}
