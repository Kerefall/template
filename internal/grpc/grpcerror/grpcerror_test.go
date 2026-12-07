package grpcerror_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Kerefall/template/internal/domain/trip"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
)

// Таблица маппинга зафиксирована заданием (п. 4.1).
func TestCode(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want codes.Code
	}{
		{name: "transport validation", err: grpcerror.InvalidArgument("bad trip_id"), want: codes.InvalidArgument},
		{name: "domain validation", err: &trip.ValidationError{Field: "price", Reason: "must not be negative"}, want: codes.InvalidArgument},
		{name: "not found", err: trip.ErrTripNotFound, want: codes.NotFound},
		{name: "completed", err: trip.ErrTripCompleted, want: codes.FailedPrecondition},
		{name: "driver busy", err: trip.ErrDriverBusy, want: codes.AlreadyExists},
		{name: "wrapped driver busy", err: fmt.Errorf("create trip: %w", trip.ErrDriverBusy), want: codes.AlreadyExists},
		{name: "unknown", err: errors.New("db is down"), want: codes.Internal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := grpcerror.Code(tc.err)
			require.Equal(t, tc.want, got)

			st := status.Convert(grpcerror.Status(context.Background(), nil, tc.err))
			require.Equal(t, tc.want, st.Code())
		})
	}
}

func TestStatus_HidesInternalDetails(t *testing.T) {
	err := grpcerror.Status(context.Background(), nil, errors.New("password=secret"))

	require.Equal(t, codes.Internal, status.Code(err))
	require.NotContains(t, err.Error(), "secret")
}

func TestStatus_Nil(t *testing.T) {
	require.NoError(t, grpcerror.Status(context.Background(), nil, nil))
}
