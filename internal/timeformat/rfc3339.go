// Package timeformat - строгий разбор дат RFC 3339 из внешних сообщений.
package timeformat

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ErrInvalid - строка не является корректной датой RFC 3339.
var ErrInvalid = errors.New("invalid RFC 3339 date-time")

// offsetLen - длина числового смещения "+HH:MM".
const offsetLen = len("+00:00")

// ParseRFC3339 разбирает дату-время RFC 3339 (дробные секунды допускаются).
//
// time.Parse проверяет смещение слишком мягко: принимает часы до 24 и минуты
// до 60 включительно, и "+03:60" молча превращается в +04:00. По RFC 3339
// (time-numoffset) часы смещения 00-23, минуты 00-59 - это проверяется здесь.
func ParseRFC3339(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: %w", ErrInvalid, err)
	}

	// Формат уже проверен time.Parse: строка оканчивается на "Z" или на
	// "+HH:MM"/"-HH:MM" из цифр.
	if s[len(s)-1] == 'Z' {
		return t, nil
	}
	offset := s[len(s)-offsetLen:]
	hours := int(offset[1]-'0')*10 + int(offset[2]-'0')
	minutes := int(offset[4]-'0')*10 + int(offset[5]-'0')
	if hours > 23 || minutes > 59 {
		return time.Time{}, fmt.Errorf("%w: time zone offset %q out of range", ErrInvalid, offset)
	}

	return t, nil
}

// UnmarshalRFC3339 разбирает JSON-строку с датой RFC 3339.
func UnmarshalRFC3339(raw json.RawMessage) (time.Time, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return time.Time{}, fmt.Errorf("%w: not a string", ErrInvalid)
	}

	return ParseRFC3339(s)
}
