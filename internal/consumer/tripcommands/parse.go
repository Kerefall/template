package tripcommands

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/timeformat"
)

// parseCommand разбирает CreateTripCommand (contracts/events/README.md).
//
// Схемы у JSON-сообщений нет, поэтому форма проверяется здесь: все поля
// обязательны (null считается отсутствием), типы должны совпадать. Неизвестные
// поля игнорируются - так продюсер сможет добавлять новые, не ломая нас.
// Каждое поле читается по точному имени ключа: encoding/json при разборе в
// структуру сопоставляет ключи без учёта регистра, и лишний "Price" молча
// переписал бы цену. Бизнес-правила (диапазоны, цена >= 0) проверяет домен.
func parseCommand(data []byte) (command, error) {
	obj, err := object(data, "")
	if err != nil {
		return command{}, err
	}

	var cmd command
	if cmd.CommandID, err = uuidField(obj, "command_id"); err != nil {
		return command{}, err
	}
	if cmd.Input.UserID, err = uuidField(obj, "user_id"); err != nil {
		return command{}, err
	}
	if cmd.Input.DriverID, err = uuidField(obj, "driver_id"); err != nil {
		return command{}, err
	}
	if cmd.Input.Start, err = pointField(obj, "start_point"); err != nil {
		return command{}, err
	}
	if cmd.Input.End, err = pointField(obj, "end_point"); err != nil {
		return command{}, err
	}
	if err = field(obj, "price", "an integer", &cmd.Input.Price); err != nil {
		return command{}, err
	}
	if cmd.IssuedAt, err = timeField(obj, "issued_at"); err != nil {
		return command{}, err
	}

	return cmd, nil
}

func object(data []byte, name string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		if name == "" {
			return nil, errors.New("message must be a valid JSON object")
		}

		return nil, fmt.Errorf("field %q must be an object", name)
	}

	return obj, nil
}

// field декодирует обязательное поле name в target.
func field(obj map[string]json.RawMessage, name, kind string, target any) error {
	raw, ok := obj[name]
	if !ok || string(raw) == "null" {
		return fmt.Errorf("field %q is required", name)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return fmt.Errorf("field %q must be %s", name, kind)
	}

	return nil
}

func uuidField(obj map[string]json.RawMessage, name string) (uuid.UUID, error) {
	var s string
	if err := field(obj, name, "a UUID string", &s); err != nil {
		return uuid.Nil, err
	}

	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, fmt.Errorf("field %q must be a UUID string", name)
	}

	return id, nil
}

func pointField(obj map[string]json.RawMessage, name string) (trip.Point, error) {
	raw, ok := obj[name]
	if !ok || string(raw) == "null" {
		return trip.Point{}, fmt.Errorf("field %q is required", name)
	}

	inner, err := object(raw, name)
	if err != nil {
		return trip.Point{}, err
	}

	var p trip.Point
	if err := field(inner, "latitude", "a number", &p.Latitude); err != nil {
		return trip.Point{}, fmt.Errorf("%s: %w", name, err)
	}
	if err := field(inner, "longitude", "a number", &p.Longitude); err != nil {
		return trip.Point{}, fmt.Errorf("%s: %w", name, err)
	}

	return p, nil
}

// timeField читает обязательную дату RFC 3339 строго: json.Unmarshal в
// time.Time принял бы смещения вроде +03:60 и +24:00.
func timeField(obj map[string]json.RawMessage, name string) (time.Time, error) {
	var raw json.RawMessage
	if err := field(obj, name, "an RFC 3339 date-time", &raw); err != nil {
		return time.Time{}, err
	}
	t, err := timeformat.UnmarshalRFC3339(raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("field %q must be an RFC 3339 date-time", name)
	}

	return t, nil
}
