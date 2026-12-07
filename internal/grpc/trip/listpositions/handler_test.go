package listpositions_test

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

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/trip/listpositions"
)

func newHandler(t *testing.T) (*listpositions.Handler, *Mockusecase) {
	t.Helper()

	uc := NewMockusecase(gomock.NewController(t))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	return listpositions.New(uc, time.Second, log), uc
}

func TestHandle_Success(t *testing.T) {
	h, uc := newHandler(t)
	id := uuid.New()
	at := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

	uc.EXPECT().List(gomock.Any(), id).Return([]position.Position{
		{ID: 1, TripID: id, Point: trip.Point{Latitude: 1, Longitude: 2}, RecordedAt: at},
		{ID: 2, TripID: id, Point: trip.Point{Latitude: 3, Longitude: 4}, RecordedAt: at.Add(time.Minute)},
	}, nil)

	got, err := h.Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: id.String()})

	require.NoError(t, err)
	require.Len(t, got.GetPositions(), 2)
	require.Equal(t, int64(2), got.GetPositions()[1].GetId())
	require.InDelta(t, 3.0, got.GetPositions()[1].GetCoordinates().GetLatitude(), 1e-9)
}

func TestHandle_EmptyRoute(t *testing.T) {
	h, uc := newHandler(t)
	id := uuid.New()

	uc.EXPECT().List(gomock.Any(), id).Return([]position.Position{}, nil)

	got, err := h.Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: id.String()})

	require.NoError(t, err)
	require.Empty(t, got.GetPositions())
}

func TestHandle_Errors(t *testing.T) {
	cases := []struct {
		name   string
		tripID string
		ucErr  error
		want   codes.Code
	}{
		{name: "trip_id is not a uuid", tripID: "abc", want: codes.InvalidArgument},
		{name: "not found", tripID: uuid.NewString(), ucErr: trip.ErrTripNotFound, want: codes.NotFound},
		{name: "unknown error", tripID: uuid.NewString(), ucErr: errors.New("boom"), want: codes.Internal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, uc := newHandler(t)
			if tc.ucErr != nil {
				uc.EXPECT().List(gomock.Any(), gomock.Any()).Return(nil, tc.ucErr)
			}

			_, err := h.Handle(context.Background(), &tripv1.ListPositionsRequest{TripId: tc.tripID})

			require.Equal(t, tc.want, status.Code(err))
		})
	}
}
