-- +goose Up

-- Ключ вставляется раньше поездки (он работает как замок для параллельных
-- повторов), поэтому внешний ключ проверяется в момент COMMIT.
CREATE TABLE idempotency_keys (
    key        UUID PRIMARY KEY,
    trip_id    UUID NOT NULL REFERENCES trips(id) ON DELETE CASCADE DEFERRABLE INITIALLY DEFERRED,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    CHECK (expires_at > created_at)
);

-- Для удаления просроченных ключей.
CREATE INDEX idempotency_keys_expires_at_idx ON idempotency_keys (expires_at);

-- Для ON DELETE CASCADE: без индекса удаление поездки читало бы всю таблицу.
CREATE INDEX idempotency_keys_trip_id_idx ON idempotency_keys (trip_id);

-- +goose Down

DROP TABLE idempotency_keys;
