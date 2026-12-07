// Package convert - перевод между сгенерированными protobuf-типами и доменной
// моделью. Сгенерированные типы дальше gRPC-слоя не уходят.
package convert

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
)

// UUID разбирает идентификатор из запроса. Пустая строка и не-UUID дают
// INVALID_ARGUMENT с именем поля.
func UUID(field, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, grpcerror.InvalidArgument(fmt.Sprintf("field %q must be a UUID", field))
	}

	return id, nil
}

// PointFromProto переводит координаты. Сообщение обязательное: nil даёт
// INVALID_ARGUMENT, а не точку (0, 0). Диапазоны проверяет домен.
func PointFromProto(field string, c *tripv1.Coordinates) (trip.Point, error) {
	if c == nil {
		return trip.Point{}, grpcerror.InvalidArgument(fmt.Sprintf("field %q is required", field))
	}

	return trip.Point{Latitude: c.GetLatitude(), Longitude: c.GetLongitude()}, nil
}

// PointToProto переводит точку в сообщение Coordinates.
func PointToProto(p trip.Point) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: p.Latitude, Longitude: p.Longitude}
}

// TimeFromProto переводит обязательную метку времени. nil и невалидная метка
// дают INVALID_ARGUMENT.
func TimeFromProto(field string, ts *timestamppb.Timestamp) (time.Time, error) {
	if ts == nil {
		return time.Time{}, grpcerror.InvalidArgument(fmt.Sprintf("field %q is required", field))
	}
	if err := ts.CheckValid(); err != nil {
		return time.Time{}, grpcerror.InvalidArgument(fmt.Sprintf("field %q is not a valid timestamp", field))
	}

	return ts.AsTime().UTC(), nil
}

// TimeToProto переводит время в метку. Нулевое время - это «не задано», в ответе
// поле опускается (nil), а не превращается в 0001-01-01.
func TimeToProto(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}

	return timestamppb.New(t)
}

// OptionalTimeToProto переводит необязательное время: nil остаётся nil.
func OptionalTimeToProto(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}

	return TimeToProto(*t)
}

// StatusToProto переводит статус поездки в enum. Незнакомый статус - UNSPECIFIED.
func StatusToProto(s trip.Status) tripv1.TripStatus {
	switch s {
	case trip.StatusActive:
		return tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		return tripv1.TripStatus_TRIP_STATUS_COMPLETED
	default:
		return tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	}
}

// TripToProto переводит поездку в ответ.
func TripToProto(t trip.Trip) *tripv1.Trip {
	return &tripv1.Trip{
		Id:             t.ID.String(),
		UserId:         t.UserID.String(),
		DriverId:       t.DriverID.String(),
		StartPoint:     PointToProto(t.Start),
		EndPoint:       PointToProto(t.End),
		Price:          t.Price,
		Status:         StatusToProto(t.Status),
		StartedAt:      TimeToProto(t.StartedAt),
		FinishedAt:     OptionalTimeToProto(t.FinishedAt),
		LastPositionAt: OptionalTimeToProto(t.LastPositionAt),
	}
}

// PositionToProto переводит точку маршрута в ответ.
func PositionToProto(p position.Position) *tripv1.Position {
	return &tripv1.Position{
		Id:          p.ID,
		TripId:      p.TripID.String(),
		Coordinates: PointToProto(p.Point),
		RecordedAt:  TimeToProto(p.RecordedAt),
	}
}
