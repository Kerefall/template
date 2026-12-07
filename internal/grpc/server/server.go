// Package server собирает gRPC-сервер: TripService поверх хендлеров методов,
// interceptor'ы, grpc_health_v1 и reflection.
package server

import (
	"context"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/interceptor"
)

// Handlers - хендлеры методов TripService, по одному на метод.
type Handlers struct {
	CreateTrip    func(context.Context, *tripv1.CreateTripRequest) (*tripv1.Trip, error)
	GetTrip       func(context.Context, *tripv1.GetTripRequest) (*tripv1.Trip, error)
	FinishTrip    func(context.Context, *tripv1.FinishTripRequest) (*tripv1.Trip, error)
	AddPosition   func(context.Context, *tripv1.AddPositionRequest) (*tripv1.Position, error)
	ListPositions func(context.Context, *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error)
	// WatchTripPositions - потоковый метод; его хендлер принимает сам поток.
	WatchTripPositions func(*tripv1.WatchTripPositionsRequest, grpc.ServerStreamingServer[tripv1.Position]) error
}

// tripService связывает сгенерированный интерфейс с хендлерами. Логики в нём нет.
type tripService struct {
	tripv1.UnimplementedTripServiceServer

	h Handlers
}

func (s tripService) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	return s.h.CreateTrip(ctx, req)
}

func (s tripService) GetTrip(ctx context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
	return s.h.GetTrip(ctx, req)
}

func (s tripService) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	return s.h.FinishTrip(ctx, req)
}

func (s tripService) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	return s.h.AddPosition(ctx, req)
}

func (s tripService) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	return s.h.ListPositions(ctx, req)
}

func (s tripService) WatchTripPositions(
	req *tripv1.WatchTripPositionsRequest,
	stream grpc.ServerStreamingServer[tripv1.Position],
) error {
	return s.h.WatchTripPositions(req, stream)
}

// keepalive: потоки WatchTripPositions живут долго, и пропавшего без FIN
// клиента (сеть упала, телефон уснул) нужно обнаружить, иначе его поток и
// подписка висели бы до остановки сервиса.
var keepaliveParams = keepalive.ServerParameters{
	Time:    30 * time.Second,
	Timeout: 10 * time.Second,
}

// New создаёт сервер со всеми interceptor'ами, health check и reflection.
func New(h Handlers, log *slog.Logger) (*grpc.Server, error) {
	opts, err := interceptor.Chain(log)
	if err != nil {
		return nil, err
	}
	opts = append(opts, grpc.KeepaliveParams(keepaliveParams))

	srv := grpc.NewServer(opts...)
	tripv1.RegisterTripServiceServer(srv, tripService{h: h})

	// Health отвечает SERVING, пока процесс жив; при остановке GracefulStop
	// закрывает и его.
	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthSrv.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(srv, healthSrv)

	// Reflection - чтобы grpcurl видел методы без proto-файла.
	reflection.Register(srv)

	return srv, nil
}
