-- +goose Up
-- Inbox: идентификаторы команд из trip.commands.v1, которые сервис уже обработал.
-- Строка вставляется в одной транзакции с поездкой: по тому, вставилась она или
-- нет (ON CONFLICT DO NOTHING), отличаем повторную доставку от новой команды.
--
-- Внешний ключ отложенный (DEFERRABLE INITIALLY DEFERRED): команда записывается
-- первой, раньше поездки, и проверка ссылки идёт на COMMIT, когда поездка уже
-- вставлена. Так повтор распознаётся до попытки создать поездку, и занятый
-- первой поездкой водитель не превращает обычный дубль в driver_busy.
CREATE TABLE processed_commands (
    command_id   UUID PRIMARY KEY,
    trip_id      UUID NOT NULL REFERENCES trips(id) ON DELETE CASCADE
                     DEFERRABLE INITIALLY DEFERRED,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX processed_commands_processed_at_idx
    ON processed_commands (processed_at);

-- +goose Down
DROP TABLE processed_commands;
