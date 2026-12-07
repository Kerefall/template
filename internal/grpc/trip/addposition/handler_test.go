package addposition_test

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
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/trip/addposition"
	"github.com/Kerefall/template/internal/model"
)

var recordedAt = time.Date(2026, 12, 7, 12, 5, 0, 0, time.UTC)

func validRequest() *tripv1.AddPositionRequest {
	return &tripv1.AddPositionRequest{
		TripId:      uuid.NewString(),
		Coordinates: &tripv1.Coordinates{Latitude: 59.93, Longitude: 30.33},
		RecordedAt:  timestamppb.New(recordedAt),
	}
}

func newHandler(t *testing.T) (*addposition.Handler, *Mockusecase) {
	t.Helper()

	uc := NewMockusecase(gomock.NewController(t))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	return addposition.New(uc, time.Second, log), uc
}

func TestHandle_Success(t *testing.T) {
	h, uc := newHandler(t)
	req := validRequest()

	uc.EXPECT().Save(gomock.Any(), gomock.Any()).
		DoAndReturn(func(_ context.Context, in model.SavePositionInput) (position.Position, error) {
			require.Equal(t, req.GetTripId(), in.TripID.String())
			require.Equal(t, trip.Point{Latitude: 59.93, Longitude: 30.33}, in.Point)
			require.Equal(t, recordedAt, in.RecordedAt)

			return position.Position{ID: 7, TripID: in.TripID, Point: in.Point, RecordedAt: in.RecordedAt}, nil
		})

	got, err := h.Handle(context.Background(), req)

	require.NoError(t, err)
	require.Equal(t, int64(7), got.GetId())
	require.Equal(t, req.GetTripId(), got.GetTripId())
	require.Equal(t, recordedAt, got.GetRecordedAt().AsTime())
}

func TestHandle_Errors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*tripv1.AddPositionRequest)
		ucErr  error
		want   codes.Code
	}{
		{name: "trip_id is not a uuid", mutate: func(r *tripv1.AddPositionRequest) { r.TripId = "x" }, want: codes.InvalidArgument},
		{name: "no coordinates", mutate: func(r *tripv1.AddPositionRequest) { r.Coordinates = nil }, want: codes.InvalidArgument},
		{name: "no recorded_at", mutate: func(r *tripv1.AddPositionRequest) { r.RecordedAt = nil }, want: codes.InvalidArgument},
		{
			name:   "invalid recorded_at",
			mutate: func(r *tripv1.AddPositionRequest) { r.RecordedAt = &timestamppb.Timestamp{Nanos: -1} },
			want:   codes.InvalidArgument,
		},
		{
			name:  "domain validation",
			ucErr: &trip.ValidationError{Field: "coordinates.latitude", Reason: "must be between -90 and 90"},
			want:  codes.InvalidArgument,
		},
		{name: "not found", ucErr: trip.ErrTripNotFound, want: codes.NotFound},
		{name: "trip completed", ucErr: trip.ErrTripCompleted, want: codes.FailedPrecondition},
		{name: "unknown error", ucErr: errors.New("boom"), want: codes.Internal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, uc := newHandler(t)
			req := validRequest()
			if tc.mutate != nil {
				tc.mutate(req)
			}
			if tc.ucErr != nil {
				uc.EXPECT().Save(gomock.Any(), gomock.Any()).Return(position.Position{}, tc.ucErr)
			}

			_, err := h.Handle(context.Background(), req)

			require.Equal(t, tc.want, status.Code(err))
		})
	}
}
