package timeformat_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/Kerefall/template/internal/timeformat"
)

func TestParseRFC3339_Valid(t *testing.T) {
	tests := []struct {
		in   string
		want time.Time
	}{
		{in: "2026-09-01T10:05:00Z", want: time.Date(2026, 9, 1, 10, 5, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00+03:00", want: time.Date(2026, 9, 1, 7, 5, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00-05:30", want: time.Date(2026, 9, 1, 15, 35, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00+23:59", want: time.Date(2026, 9, 0, 10, 6, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00-23:59", want: time.Date(2026, 9, 2, 10, 4, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00+00:00", want: time.Date(2026, 9, 1, 10, 5, 0, 0, time.UTC)},
		{in: "2026-09-01T10:05:00.123456Z", want: time.Date(2026, 9, 1, 10, 5, 0, 123456000, time.UTC)},
		{in: "2026-09-01T10:05:00.5+03:00", want: time.Date(2026, 9, 1, 7, 5, 0, 500000000, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := timeformat.ParseRFC3339(tt.in)
			require.NoError(t, err)
			require.True(t, tt.want.Equal(got), "got %s, want %s", got.UTC(), tt.want)
		})
	}
}

func TestParseRFC3339_Invalid(t *testing.T) {
	for _, in := range []string{
		"2026-09-01T10:05:00+03:60", // минуты смещения 00-59
		"2026-09-01T10:05:00+24:00", // часы смещения 00-23
		"2026-09-01T10:05:00-24:00",
		"2026-09-01T10:05:00+24:60",
		"2026-09-01T10:05:00+99:99",
		"2026-09-01T10:05:00+0300", // без двоеточия
		"2026-09-01T10:05:00+03",
		"2026-09-01T10:05:00",   // без смещения
		"2026-09-01 10:05:00Z",  // пробел вместо T
		"2026-09-01T25:05:00Z",  // часы
		"2026-02-30T10:05:00Z",  // нет такой даты
		"2026-09-01T10:05:00.Z", // пустая дробная часть
		"",
		"Z",
	} {
		t.Run(in, func(t *testing.T) {
			_, err := timeformat.ParseRFC3339(in)
			require.ErrorIs(t, err, timeformat.ErrInvalid)
		})
	}
}

func TestUnmarshalRFC3339(t *testing.T) {
	got, err := timeformat.UnmarshalRFC3339(json.RawMessage(`"2026-09-01T10:05:00+03:00"`))
	require.NoError(t, err)
	require.True(t, time.Date(2026, 9, 1, 7, 5, 0, 0, time.UTC).Equal(got))

	for _, raw := range []string{`"2026-09-01T10:05:00+03:60"`, `123`, `null`, `{}`} {
		_, err := timeformat.UnmarshalRFC3339(json.RawMessage(raw))
		require.ErrorIs(t, err, timeformat.ErrInvalid, raw)
	}
}
