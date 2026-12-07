// Package listpositions - gRPC-метод ListPositions.
package listpositions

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

func (h *Handler) Handle(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	tripID, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	ctx, cancel := context.WithTimeout(ctx, h.timeout)
	defer cancel()

	positions, err := h.usecase.List(ctx, tripID)
	if err != nil {
		return nil, grpcerror.Status(ctx, h.log, err)
	}

	resp := &tripv1.ListPositionsResponse{Positions: make([]*tripv1.Position, 0, len(positions))}
	for _, p := range positions {
		resp.Positions = append(resp.Positions, convert.PositionToProto(p))
	}

	return resp, nil
}
