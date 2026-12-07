package pushgrpc

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pushv1 "github.com/Kerefall/template/internal/generated/push/v1"
)

type fakePush struct {
	pushv1.UnimplementedPushServiceServer

	got   chan *pushv1.SendPushRequest
	err   error
	delay time.Duration
}

func (f *fakePush) SendPush(ctx context.Context, req *pushv1.SendPushRequest) (*pushv1.SendPushResponse, error) {
	f.got <- req

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
	}
	if f.err != nil {
		return nil, f.err
	}

	return &pushv1.SendPushResponse{MessageId: "m-1"}, nil
}

func newClient(t *testing.T, fake *fakePush, timeout time.Duration) *Client {
	t.Helper()

	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	pushv1.RegisterPushServiceServer(srv, fake)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)

	c := newWithConn(conn, timeout)
	t.Cleanup(c.Close)

	return c
}

func TestRequestPosition_SendsCommand(t *testing.T) {
	fake := &fakePush{got: make(chan *pushv1.SendPushRequest, 2)}
	c := newClient(t, fake, time.Second)
	driverID, tripID := uuid.New(), uuid.New()

	require.NoError(t, c.RequestPosition(context.Background(), driverID, tripID))
	require.NoError(t, c.RequestPosition(context.Background(), driverID, tripID), "connection is reused")

	first, second := <-fake.got, <-fake.got
	require.Equal(t, pushv1.PushKind_PUSH_KIND_REQUEST_POSITION, first.GetKind())
	require.Equal(t, driverID.String(), first.GetRecipientId())
	require.Equal(t, tripID.String(), first.GetData()["trip_id"])
	require.NoError(t, uuid.Validate(first.GetRequestId()))
	require.NotEqual(t, first.GetRequestId(), second.GetRequestId(), "request_id is new on every call")
}

func TestRequestPosition_ClassifiesCodes(t *testing.T) {
	cases := []struct {
		code codes.Code
		want error
	}{
		{codes.Unavailable, ErrUnavailable},
		{codes.ResourceExhausted, ErrResourceExhausted},
		{codes.InvalidArgument, ErrRejected},
		{codes.Internal, ErrFailed},
	}

	for _, tc := range cases {
		t.Run(tc.code.String(), func(t *testing.T) {
			fake := &fakePush{got: make(chan *pushv1.SendPushRequest, 1), err: status.Error(tc.code, "nope")}
			c := newClient(t, fake, time.Second)

			err := c.RequestPosition(context.Background(), uuid.New(), uuid.New())

			require.ErrorIs(t, err, tc.want)
			require.Contains(t, err.Error(), "code="+tc.code.String())
		})
	}
}

func TestRequestPosition_Timeout(t *testing.T) {
	fake := &fakePush{got: make(chan *pushv1.SendPushRequest, 1), delay: time.Second}
	c := newClient(t, fake, 50*time.Millisecond)

	start := time.Now()
	err := c.RequestPosition(context.Background(), uuid.New(), uuid.New())

	require.ErrorIs(t, err, ErrDeadlineExceeded)
	require.Less(t, time.Since(start), 500*time.Millisecond, "PUSH_REQUEST_TIMEOUT bounds the call")
	require.False(t, errors.Is(err, ErrUnavailable))
}
