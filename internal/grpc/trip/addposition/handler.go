// Package addposition - gRPC-метод AddPosition.
package addposition

import (
	"context"
	"log/slog"
	"time"

	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/convert"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
	"github.com/Kerefall/template/internal/model"
)

type Handler struct {
	usecase usecase
	timeout time.Duration
	log     *slog.Logger
}

func New(usecase usecase, timeout time.Duration, log *slog.Logger) *Handler {
	return &Handler{usecase: usecase, timeout: timeout, log: log}
}

func (h *Handler) Handle(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	in, err := parseInput(req)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	saved, err := h.usecase.Save(ctx, in)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	return convert.PositionToProto(saved), nil
}

// parseInput проверяет форму запроса; диапазоны координат и «время из будущего»
// проверяет домен.
func parseInput(req *tripv1.AddPositionRequest) (model.SavePositionInput, error) {
	tripID, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return model.SavePositionInput{}, err
	}
	point, err := convert.PointFromProto("coordinates", req.GetCoordinates())
	if err != nil {
		return model.SavePositionInput{}, err
	}
	recordedAt, err := convert.TimeFromProto("recorded_at", req.GetRecordedAt())
	if err != nil {
		return model.SavePositionInput{}, err
	}

	return model.SavePositionInput{TripID: tripID, Point: point, RecordedAt: recordedAt}, nil
}
