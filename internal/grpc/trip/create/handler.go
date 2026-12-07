// Package create - gRPC-метод CreateTrip.
package create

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

func (h *Handler) Handle(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	in, err := parseInput(req)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	created, err := h.usecase.Create(ctx, in)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	return convert.TripToProto(created), nil
}

// parseInput проверяет только форму запроса (UUID, наличие координат), а
// бизнес-правила (диапазоны, цена) проверяет домен - тот же, что и у HTTP.
func parseInput(req *tripv1.CreateTripRequest) (model.CreateTripInput, error) {
	userID, err := convert.UUID("user_id", req.GetUserId())
	if err != nil {
		return model.CreateTripInput{}, err
	}
	driverID, err := convert.UUID("driver_id", req.GetDriverId())
	if err != nil {
		return model.CreateTripInput{}, err
	}
	start, err := convert.PointFromProto("start_point", req.GetStartPoint())
	if err != nil {
		return model.CreateTripInput{}, err
	}
	end, err := convert.PointFromProto("end_point", req.GetEndPoint())
	if err != nil {
		return model.CreateTripInput{}, err
	}

	return model.CreateTripInput{
		UserID:   userID,
		DriverID: driverID,
		Start:    start,
		End:      end,
		Price:    req.GetPrice(),
	}, nil
}
