package create_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/trip/create"
	"github.com/Kerefall/template/internal/model"
)

var startedAt = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func validRequest() *tripv1.CreateTripRequest {
	return &tripv1.CreateTripRequest{
		UserId:     uuid.NewString(),
		DriverId:   uuid.NewString(),
		StartPoint: &tripv1.Coordinates{Latitude: 59.9398, Longitude: 30.3146},
		EndPoint:   &tripv1.Coordinates{Latitude: 59.929, Longitude: 30.3626},
		Price:      1450,
	}
}

func newHandler(t *testing.T) (*create.Handler, *Mockusecase) {
	t.Helper()

	uc := NewMockusecase(gomock.NewController(t))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	return create.New(uc, time.Second, log), uc
}

func TestHandle_Success(t *testing.T) {
	h, uc := newHandler(t)
	req := validRequest()

	uc.EXPECT().Create(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, in model.CreateTripInput) (trip.Trip, error) {
			require.Equal(t, req.GetUserId(), in.UserID.String())
			require.Equal(t, req.GetDriverId(), in.DriverID.String())
			require.Equal(t, trip.Point{Latitude: 59.9398, Longitude: 30.3146}, in.Start)
			require.Equal(t, int64(1450), in.Price)

			return trip.Trip{
				ID: uuid.New(), UserID: in.UserID, DriverID: in.DriverID,
				Start: in.Start, End: in.End, Price: in.Price,
				Status: trip.StatusActive, StartedAt: startedAt,
			}, nil
		})

	got, err := h.Handle(context.Background(), req)

	require.NoError(t, err)
	require.Equal(t, tripv1.TripStatus_TRIP_STATUS_ACTIVE, got.GetStatus())
	require.Equal(t, req.GetDriverId(), got.GetDriverId())
	require.Equal(t, startedAt, got.GetStartedAt().AsTime())
	require.Nil(t, got.GetFinishedAt())
}

func TestHandle_Errors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*tripv1.CreateTripRequest)
		ucErr  error // nil - usecase не вызывается
		want   codes.Code
	}{
		{name: "user_id is not a uuid", mutate: func(r *tripv1.CreateTripRequest) { r.UserId = "abc" }, want: codes.InvalidArgument},
		{name: "empty driver_id", mutate: func(r *tripv1.CreateTripRequest) { r.DriverId = "" }, want: codes.InvalidArgument},
		{name: "no start_point", mutate: func(r *tripv1.CreateTripRequest) { r.StartPoint = nil }, want: codes.InvalidArgument},
		{name: "no end_point", mutate: func(r *tripv1.CreateTripRequest) { r.EndPoint = nil }, want: codes.InvalidArgument},
		{
			name:  "domain validation",
			ucErr: &trip.ValidationError{Field: "price", Reason: "must not be negative"},
			want:  codes.InvalidArgument,
		},
		{name: "driver busy", ucErr: trip.ErrDriverBusy, want: codes.AlreadyExists},
		{name: "unknown error", ucErr: errors.New("db is down"), want: codes.Internal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, uc := newHandler(t)
			req := validRequest()
			if tc.mutate != nil {
				tc.mutate(req)
			}
			if tc.ucErr != nil {
				uc.EXPECT().Create(gomock.Any(), gomock.Any()).Return(trip.Trip{}, tc.ucErr)
			}

			_, err := h.Handle(context.Background(), req)

			require.Equal(t, tc.want, status.Code(err))
			if tc.want == codes.Internal {
				require.NotContains(t, status.Convert(err).Message(), "db is down", "internal details must not leak")
			}
		})
	}
}
