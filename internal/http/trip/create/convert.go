package create

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/Kerefall/template/internal/domain/trip"
	api "github.com/Kerefall/template/internal/generated"
	"github.com/Kerefall/template/internal/http/domainerror"
	"github.com/Kerefall/template/internal/model"
)

// Допустимые поля тела запроса. Имена сравниваются точно, с учётом регистра:
// encoding/json при разборе в структуру сопоставляет ключи без учёта регистра,
// и тогда лишний "Price" или "DRIVER_ID" молча переписал бы значение.
var (
	bodyFields  = []string{"user_id", "driver_id", "start_point", "end_point", "price"}
	pointFields = []string{"latitude", "longitude"}
)

// parseInput разбирает тело запроса. Здесь проверяется только форма JSON
// (обязательные поля, неизвестные поля, типы), а бизнес-правила проверяет домен.
//
// Сначала тело разбирается в map: так видны точные имена ключей, и любой ключ,
// кроме разрешённых (в том числе отличающийся только регистром), даёт 400. Только
// после этого тело декодируется в структуру: других ключей в нём уже нет, и
// сопоставление без учёта регистра ничего не подменит.
func parseInput(body []byte) (model.CreateTripInput, error) {
	raw, err := parseObject(body, "", bodyFields)
	if err != nil {
		return model.CreateTripInput{}, err
	}
	for _, key := range []string{"start_point", "end_point"} {
		if _, err := parseObject(raw[key], key+".", pointFields); err != nil {
			return model.CreateTripInput{}, err
		}
	}

	var data api.TripData
	if err := json.Unmarshal(body, &data); err != nil {
		return model.CreateTripInput{}, domainerror.InvalidRequest("request body has fields of the wrong type")
	}

	return model.CreateTripInput{
		UserID:   data.UserId,
		DriverID: data.DriverId,
		Start:    trip.Point{Latitude: data.StartPoint.Latitude, Longitude: data.StartPoint.Longitude},
		End:      trip.Point{Latitude: data.EndPoint.Latitude, Longitude: data.EndPoint.Longitude},
		Price:    data.Price,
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

		return nil, domainerror.InvalidRequest(fmt.Sprintf("field %q must be an object", strings.TrimSuffix(prefix, ".")))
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

func toResponse(t trip.Trip) api.Trip {
	return api.Trip{
		Id:             t.ID,
		UserId:         t.UserID,
		DriverId:       t.DriverID,
		StartPoint:     api.Coordinates{Latitude: t.Start.Latitude, Longitude: t.Start.Longitude},
		EndPoint:       api.Coordinates{Latitude: t.End.Latitude, Longitude: t.End.Longitude},
		Price:          t.Price,
		Status:         api.TripStatus(t.Status),
		StartedAt:      t.StartedAt,
		FinishedAt:     t.FinishedAt,
		LastPositionAt: t.LastPositionAt,
	}
}
