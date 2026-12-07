package save

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	api "github.com/Kerefall/template/internal/generated"
	"github.com/Kerefall/template/internal/http/domainerror"
	"github.com/Kerefall/template/internal/model"
	"github.com/Kerefall/template/internal/timeformat"
)

// Допустимые поля тела запроса. Имена сравниваются точно, с учётом регистра:
// encoding/json при разборе в структуру сопоставляет ключи без учёта регистра,
// и тогда лишний "Latitude" или "RECORDED_AT" молча переписал бы значение.
var (
	bodyFields        = []string{"coordinates", "recorded_at"}
	coordinatesFields = []string{"latitude", "longitude"}
)

// parseInput разбирает тело запроса. Здесь проверяется только форма JSON, а диапазоны
// координат и «время из будущего» проверяет домен.
//
// Тело разбирается в map, а не в структуру: так видны точные имена ключей, и любой
// ключ, кроме разрешённых (в том числе отличающийся только регистром), даёт 400.
func parseInput(tripID uuid.UUID, body []byte) (model.SavePositionInput, error) {
	raw, err := parseObject(body, "", bodyFields)
	if err != nil {
		return model.SavePositionInput{}, err
	}

	coordinates, err := parseObject(raw["coordinates"], "coordinates.", coordinatesFields)
	if err != nil {
		return model.SavePositionInput{}, err
	}

	var latitude, longitude float64
	if err := json.Unmarshal(coordinates["latitude"], &latitude); err != nil {
		return model.SavePositionInput{}, domainerror.InvalidRequest(`field "coordinates.latitude" must be a number`)
	}
	if err := json.Unmarshal(coordinates["longitude"], &longitude); err != nil {
		return model.SavePositionInput{}, domainerror.InvalidRequest(`field "coordinates.longitude" must be a number`)
	}

	// Не json.Unmarshal в time.Time: он принимает смещения вроде +03:60 и +24:00.
	recordedAt, err := timeformat.UnmarshalRFC3339(raw["recorded_at"])
	if err != nil {
		return model.SavePositionInput{}, domainerror.InvalidRequest(`field "recorded_at" must be an RFC 3339 date-time`)
	}

	return model.SavePositionInput{
		TripID:     tripID,
		Point:      trip.Point{Latitude: latitude, Longitude: longitude},
		RecordedAt: recordedAt,
	}, nil
}

// parseObject разбирает JSON-объект и проверяет, что в нём есть все поля allowed
// (не null) и нет ни одного другого. prefix - путь объекта для текста ошибки.
func parseObject(data []byte, prefix string, allowed []string) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		if prefix == "" {
			return nil, domainerror.InvalidRequest("request body must be a valid JSON object")
		}

		return nil, domainerror.InvalidRequest(fmt.Sprintf("field %q must be an object", prefix[:len(prefix)-1]))
	}

	for key := range obj {
		if !slices.Contains(allowed, key) {
			return nil, domainerror.InvalidRequest(fmt.Sprintf("unknown field %q", prefix+key))
		}
	}
	for _, key := range allowed {
		if value, ok := obj[key]; !ok || string(value) == "null" {
			return nil, domainerror.InvalidRequest(fmt.Sprintf("field %q is required", prefix+key))
		}
	}

	return obj, nil
}

func toResponse(p position.Position) api.TripPosition {
	return api.TripPosition{
		Id:          p.ID,
		TripId:      p.TripID,
		Coordinates: api.Coordinates{Latitude: p.Point.Latitude, Longitude: p.Point.Longitude},
		RecordedAt:  p.RecordedAt,
	}
}
