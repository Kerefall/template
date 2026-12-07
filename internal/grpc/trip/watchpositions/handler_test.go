package watchpositions_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/server"
	"github.com/Kerefall/template/internal/grpc/trip/watchpositions"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

const waitFor = 2 * time.Second

func discard() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newHub(t *testing.T, buffer int) *streams.Hub {
	t.Helper()

	h, err := streams.New(buffer)
	require.NoError(t, err)

	return h
}

// hubUsecase - usecase, который подписывает на настоящий hub, как Watch после
// успешной проверки поездки.
func hubUsecase(t *testing.T, h *streams.Hub) *Mockusecase {
	t.Helper()

	uc := NewMockusecase(gomock.NewController(t))
	uc.EXPECT().Watch(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, id uuid.UUID) (*streams.Subscription, error) {
			return h.Subscribe(id)
		}).AnyTimes()

	return uc
}

// startServer поднимает настоящий gRPC-сервер (с interceptor'ами) на bufconn.
func startServer(t *testing.T, uc *Mockusecase) tripv1.TripServiceClient {
	t.Helper()

	handler := watchpositions.New(uc, time.Second, discard())
	srv, err := server.New(server.Handlers{
		WatchTripPositions: func(req *tripv1.WatchTripPositionsRequest, s grpc.ServerStreamingServer[tripv1.Position]) error {
			return handler.Handle(req, s)
		},
	}, discard())
	require.NoError(t, err)

	lis := bufconn.Listen(1 << 20)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)

	// Сначала соединение клиента, потом сервер: Stop не ждёт потоков, которые
	// тест мог оставить открытыми.
	t.Cleanup(func() {
		_ = conn.Close()
		srv.Stop()
	})

	return tripv1.NewTripServiceClient(conn)
}

func watch(t *testing.T, ctx context.Context, client tripv1.TripServiceClient, id uuid.UUID) grpc.ServerStreamingClient[tripv1.Position] {
	t.Helper()

	stream, err := client.WatchTripPositions(ctx, &tripv1.WatchTripPositionsRequest{TripId: id.String()})
	require.NoError(t, err)

	return stream
}

// waitSubscribers ждёт, пока в hub окажется нужное число подписчиков: вызов
// на клиенте возвращается раньше, чем сервер успевает подписаться.
func waitSubscribers(t *testing.T, h *streams.Hub, n int) {
	t.Helper()

	require.Eventually(t, func() bool { return h.Subscribers() == n }, waitFor, 5*time.Millisecond)
}

func TestWatch_SeveralSubscribersReceivePositions(t *testing.T) {
	h := newHub(t, 8)
	client := startServer(t, hubUsecase(t, h))
	tripID := uuid.New()

	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()

	a := watch(t, ctx, client, tripID)
	b := watch(t, ctx, client, tripID)
	waitSubscribers(t, h, 2)

	h.Publish(position.Position{ID: 1, TripID: tripID})
	h.Publish(position.Position{ID: 2, TripID: tripID})
	h.Publish(position.Position{ID: 3, TripID: uuid.New()}) // чужая поездка

	for _, s := range []grpc.ServerStreamingClient[tripv1.Position]{a, b} {
		for _, want := range []int64{1, 2} {
			got, err := s.Recv()
			require.NoError(t, err)
			require.Equal(t, want, got.GetId())
			require.Equal(t, tripID.String(), got.GetTripId())
		}
	}
}

func TestWatch_FinishClosesStreamWithOK(t *testing.T) {
	h := newHub(t, 8)
	client := startServer(t, hubUsecase(t, h))
	tripID := uuid.New()

	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()

	s := watch(t, ctx, client, tripID)
	waitSubscribers(t, h, 1)

	h.Publish(position.Position{ID: 1, TripID: tripID})
	h.CloseTrip(tripID)

	got, err := s.Recv()
	require.NoError(t, err)
	require.Equal(t, int64(1), got.GetId())

	_, err = s.Recv()
	require.ErrorIs(t, err, io.EOF, "finish должен закрыть поток со статусом OK")
	waitSubscribers(t, h, 0)
}

func TestWatch_ClientDisconnectUnsubscribes(t *testing.T) {
	h := newHub(t, 8)
	client := startServer(t, hubUsecase(t, h))
	tripID := uuid.New()

	ctx, cancel := context.WithCancel(context.Background())
	s := watch(t, ctx, client, tripID)
	waitSubscribers(t, h, 1)

	cancel()
	_, err := s.Recv()
	require.Equal(t, codes.Canceled, status.Code(err))

	// Подписка снята, хендлер вышел - goleak в TestMain проверит, что горутин не осталось.
	waitSubscribers(t, h, 0)
}

func TestWatch_ServiceStopEndsWithUnavailable(t *testing.T) {
	h := newHub(t, 8)
	client := startServer(t, hubUsecase(t, h))
	tripID := uuid.New()

	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()

	s := watch(t, ctx, client, tripID)
	waitSubscribers(t, h, 1)

	h.Close()

	_, err := s.Recv()
	require.Equal(t, codes.Unavailable, status.Code(err))

	// После остановки новые подписки отклоняются тем же кодом.
	_, err = watch(t, ctx, client, tripID).Recv()
	require.Equal(t, codes.Unavailable, status.Code(err))
}

func TestWatch_UsecaseErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		code codes.Code
	}{
		{name: "trip not found", err: trip.ErrTripNotFound, code: codes.NotFound},
		{name: "trip completed", err: trip.ErrTripCompleted, code: codes.FailedPrecondition},
		{name: "database down", err: errors.New("connection refused"), code: codes.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uc := NewMockusecase(gomock.NewController(t))
			uc.EXPECT().Watch(gomock.Any(), gomock.Any()).Return(nil, tt.err)
			client := startServer(t, uc)

			ctx, cancel := context.WithTimeout(context.Background(), waitFor)
			defer cancel()

			_, err := watch(t, ctx, client, uuid.New()).Recv()
			require.Equal(t, tt.code, status.Code(err))
		})
	}
}

func TestWatch_InvalidTripID(t *testing.T) {
	uc := NewMockusecase(gomock.NewController(t)) // Watch не должен вызываться
	client := startServer(t, uc)

	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()

	stream, err := client.WatchTripPositions(ctx, &tripv1.WatchTripPositionsRequest{TripId: "not-a-uuid"})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

// blockingStream - поток, Send которого висит, пока его не отпустят: так ведёт
// себя клиент, переставший читать (окно flow control переполнено).
type blockingStream struct {
	ctx     context.Context
	sending chan struct{}
	release chan struct{}
}

func (s *blockingStream) Context() context.Context { return s.ctx }

func (s *blockingStream) Send(*tripv1.Position) error {
	s.sending <- struct{}{}
	<-s.release

	return nil
}

func TestWatch_SlowClientIsDisconnected(t *testing.T) {
	h := newHub(t, 2)
	handler := watchpositions.New(hubUsecase(t, h), time.Second, discard())
	tripID := uuid.New()

	stream := &blockingStream{
		ctx:     context.Background(),
		sending: make(chan struct{}, 1),
		release: make(chan struct{}),
	}
	done := make(chan error, 1)
	go func() {
		done <- handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: tripID.String()}, stream)
	}()
	waitSubscribers(t, h, 1)

	// Первая точка ушла в Send и застряла там; следующие две заполняют буфер,
	// четвёртая его переполняет - hub отключает подписчика.
	h.Publish(position.Position{ID: 1, TripID: tripID})
	<-stream.sending
	for id := int64(2); id <= 4; id++ {
		h.Publish(position.Position{ID: id, TripID: tripID})
	}
	require.Equal(t, 0, h.Subscribers(), "медленный клиент должен быть отключён")

	// Другие подписчики той же поездки продолжают получать точки.
	other, err := h.Subscribe(tripID)
	require.NoError(t, err)
	defer other.Unsubscribe()
	h.Publish(position.Position{ID: 5, TripID: tripID})
	require.Equal(t, int64(5), (<-other.C()).ID)

	close(stream.release)
	select {
	case err := <-done:
		require.Equal(t, codes.ResourceExhausted, status.Code(err))
	case <-time.After(waitFor):
		t.Fatal("хендлер не завершился после отключения медленного клиента")
	}
}
