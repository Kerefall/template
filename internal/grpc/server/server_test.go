package server_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	reflectionpb "google.golang.org/grpc/reflection/grpc_reflection_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/server"
)

func start(t *testing.T, h server.Handlers) *grpc.ClientConn {
	t.Helper()

	srv, err := server.New(h, slog.New(slog.NewTextHandler(io.Discard, nil)))
	require.NoError(t, err)

	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.GracefulStop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	return conn
}

func TestServer_RoutesToHandlers(t *testing.T) {
	conn := start(t, server.Handlers{
		GetTrip: func(_ context.Context, req *tripv1.GetTripRequest) (*tripv1.Trip, error) {
			return &tripv1.Trip{Id: req.GetTripId(), Status: tripv1.TripStatus_TRIP_STATUS_ACTIVE}, nil
		},
		FinishTrip: func(context.Context, *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
			return nil, status.Error(codes.FailedPrecondition, "completed")
		},
	})
	client := tripv1.NewTripServiceClient(conn)

	got, err := client.GetTrip(context.Background(), &tripv1.GetTripRequest{TripId: "42"})
	require.NoError(t, err)
	require.Equal(t, "42", got.GetId())

	_, err = client.FinishTrip(context.Background(), &tripv1.FinishTripRequest{TripId: "42"})
	require.Equal(t, codes.FailedPrecondition, status.Code(err))
}

func TestServer_RecoversPanic(t *testing.T) {
	conn := start(t, server.Handlers{
		GetTrip: func(context.Context, *tripv1.GetTripRequest) (*tripv1.Trip, error) {
			panic("boom")
		},
	})

	_, err := tripv1.NewTripServiceClient(conn).GetTrip(context.Background(), &tripv1.GetTripRequest{})

	require.Equal(t, codes.Internal, status.Code(err))
}

func TestServer_Health(t *testing.T) {
	conn := start(t, server.Handlers{})

	resp, err := healthpb.NewHealthClient(conn).Check(context.Background(),
		&healthpb.HealthCheckRequest{Service: tripv1.TripService_ServiceDesc.ServiceName})

	require.NoError(t, err)
	require.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())
}

func TestServer_Reflection(t *testing.T) {
	conn := start(t, server.Handlers{})

	stream, err := reflectionpb.NewServerReflectionClient(conn).ServerReflectionInfo(context.Background())
	require.NoError(t, err)
	require.NoError(t, stream.Send(&reflectionpb.ServerReflectionRequest{
		MessageRequest: &reflectionpb.ServerReflectionRequest_ListServices{},
	}))
	resp, err := stream.Recv()
	require.NoError(t, err)
	require.NoError(t, stream.CloseSend())

	names := make([]string, 0, len(resp.GetListServicesResponse().GetService()))
	for _, s := range resp.GetListServicesResponse().GetService() {
		names = append(names, s.GetName())
	}
	require.Contains(t, names, "tripgo.trip.v1.TripService")
	require.Contains(t, names, "grpc.health.v1.Health")
}
