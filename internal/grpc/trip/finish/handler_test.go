package finish_test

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
	"github.com/Kerefall/template/internal/grpc/trip/finish"
)

func newHandler(t *testing.T) (*finish.Handler, *Mockusecase) {
	t.Helper()

	uc := NewMockusecase(gomock.NewController(t))
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	return finish.New(uc, time.Second, log), uc
}

func TestHandle_Success(t *testing.T) {
	h, uc := newHandler(t)
	id := uuid.New()
	finished := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)

	uc.EXPECT().Finish(gomock.Any(), id).Return(trip.Trip{ID: id, Status: trip.StatusCompleted, FinishedAt: &finished}, nil)

	got, err := h.Handle(context.Background(), &tripv1.FinishTripRequest{TripId: id.String()})

	require.NoError(t, err)
	require.Equal(t, tripv1.TripStatus_TRIP_STATUS_COMPLETED, got.GetStatus())
	require.Equal(t, finished, got.GetFinishedAt().AsTime())
}

func TestHandle_Errors(t *testing.T) {
	cases := []struct {
		name   string
		tripID string
		ucErr  error
		want   codes.Code
	}{
		{name: "trip_id is not a uuid", tripID: "not-a-uuid", want: codes.InvalidArgument},
		{name: "not found", tripID: uuid.NewString(), ucErr: trip.ErrTripNotFound, want: codes.NotFound},
		{name: "already completed", tripID: uuid.NewString(), ucErr: trip.ErrTripCompleted, want: codes.FailedPrecondition},
		{name: "unknown error", tripID: uuid.NewString(), ucErr: errors.New("boom"), want: codes.Internal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, uc := newHandler(t)
			if tc.ucErr != nil {
				uc.EXPECT().Finish(gomock.Any(), gomock.Any()).Return(trip.Trip{}, tc.ucErr)
			}

			_, err := h.Handle(context.Background(), &tripv1.FinishTripRequest{TripId: tc.tripID})

			require.Equal(t, tc.want, status.Code(err))
		})
	}
}
