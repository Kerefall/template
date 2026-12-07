// Package watchpositions - gRPC-метод WatchTripPositions (server streaming).
package watchpositions

import (
	"context"
	"errors"
	"log/slog"
	"time"

	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/convert"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

// sender - то, что нужно хендлеру от потока gRPC. Сгенерированный
// grpc.ServerStreamingServer[tripv1.Position] ему удовлетворяет.
type sender interface {
	Context() context.Context
	Send(*tripv1.Position) error
}

type Handler struct {
	usecase usecase
	timeout time.Duration
	log     *slog.Logger
}

// New создаёт хендлер. timeout ограничивает только проверку поездки при
// подписке, сам поток живёт, пока поездка активна и клиент на связи.
func New(usecase usecase, timeout time.Duration, log *slog.Logger) *Handler {
	return &Handler{usecase: usecase, timeout: timeout, log: log}
}

// Handle подписывает клиента и пересылает ему координаты, пока:
//   - поездка не завершится - поток закрывается со статусом OK;
//   - клиент не отвалится (контекст потока отменён) - выходим, подписка снимается;
//   - клиент не отстанет настолько, что переполнится его буфер, -
//     RESOURCE_EXHAUSTED;
//   - сервис не начнёт останавливаться - UNAVAILABLE.
//
// Горутин хендлер не создаёт, а подписка снимается в defer, поэтому на каждого
// отвалившегося клиента ничего не остаётся.
func (h *Handler) Handle(req *tripv1.WatchTripPositionsRequest, stream sender) error {
	ctx := stream.Context()

	tripID, err := convert.UUID("trip_id", req.GetTripId())
	if err != nil {
		return grpcerror.Status(ctx, h.log, err)
	}

	subCtx, cancel := context.WithTimeout(ctx, h.timeout)
	sub, err := h.usecase.Watch(subCtx, tripID)
	cancel()
	if err != nil {
		return grpcerror.Status(ctx, h.log, err)
	}
	defer sub.Unsubscribe()

	for {
		// Причину окончания проверяем раньше, чем берём следующую точку: у
		// отключённого медленного клиента в буфере могут остаться точки, но
		// досылать их не нужно.
		select {
		case <-sub.Done():
			return h.ended(ctx, sub.Err())
		default:
		}

		select {
		case <-ctx.Done():
			// Клиент отключился или отменил вызов.
			return ctx.Err()
		case <-sub.Done():
			return h.ended(ctx, sub.Err())
		case p, ok := <-sub.C():
			if !ok {
				return h.ended(ctx, sub.Err())
			}
			if err := stream.Send(convert.PositionToProto(p)); err != nil {
				return err
			}
		}
	}
}

// ended превращает причину окончания подписки в результат вызова.
func (h *Handler) ended(ctx context.Context, reason error) error {
	switch {
	case reason == nil, errors.Is(reason, streams.ErrTripFinished):
		return nil
	case errors.Is(reason, streams.ErrSlowSubscriber):
		h.log.WarnContext(ctx, "position stream closed: slow client")
		return grpcerror.Status(ctx, h.log, reason)
	default:
		return grpcerror.Status(ctx, h.log, reason)
	}
}
