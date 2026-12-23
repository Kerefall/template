package transaction

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

// fakeTx реализует только Rollback, остальные методы pgx.Tx тест не вызывает.
type fakeTx struct {
	pgx.Tx
	err error
}

func (tx fakeTx) Rollback(context.Context) error { return tx.err }

func TestRollbackLogsFailure(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		wantLog bool
	}{
		{"success", nil, false},
		{"already closed", pgx.ErrTxClosed, false},
		{"failure", errors.New("connection reset"), true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			m := NewManager(nil, slog.New(slog.NewTextHandler(&logs, nil)))

			m.rollback(context.Background(), fakeTx{err: tc.err})

			if !tc.wantLog {
				require.Empty(t, logs.String())
				return
			}
			require.Contains(t, logs.String(), "level=WARN")
			require.Contains(t, logs.String(), "connection reset")
		})
	}
}
