// Package finish - gRPC-метод FinishTrip.
package finish

import (
	"context"
	"log/slog"
	"time"

	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/convert"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
)

type Handler struct {
	usecase usecase
	timeout time.Duration
	log     *slog.Logger
}

func New(usecase usecase, timeout time.Duration, log *slog.Logger) *Handler {
	return &Handler{usecase: usecase, timeout: timeout, log: log}
}

func (h *Handler) Handle(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	id, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	t, err := h.usecase.Finish(ctx, id)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	return convert.TripToProto(t), nil
}
