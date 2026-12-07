package convert_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Kerefall/template/internal/domain/position"
	"github.com/Kerefall/template/internal/domain/trip"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	"github.com/Kerefall/template/internal/grpc/convert"
	"github.com/Kerefall/template/internal/grpc/grpcerror"
)

var at = time.Date(2026, 12, 7, 12, 0, 0, 123456000, time.UTC)

func requireInvalidArgument(t *testing.T, err error) {
	t.Helper()

	code, _ := grpcerror.Code(err)
	require.Equal(t, codes.InvalidArgument, code)
}

func TestTripToProto_Active(t *testing.T) {
	tr := trip.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(),
		Start: trip.Point{Latitude: 1, Longitude: 2}, End: trip.Point{Latitude: 3, Longitude: 4},
		Price: 1450, Status: trip.StatusActive, StartedAt: at,
	}

	got := convert.TripToProto(tr)

	require.Equal(t, tr.ID.String(), got.GetId())
	require.Equal(t, tr.UserID.String(), got.GetUserId())
	require.Equal(t, tr.DriverID.String(), got.GetDriverId())
	require.InDelta(t, 3.0, got.GetEndPoint().GetLatitude(), 1e-9)
	require.Equal(t, int64(1450), got.GetPrice())
	require.Equal(t, tripv1.TripStatus_TRIP_STATUS_ACTIVE, got.GetStatus())
	require.Equal(t, at, got.GetStartedAt().AsTime())
	// nil в домене - поле не заполнено, а не 1970-01-01.
	require.Nil(t, got.GetFinishedAt())
	require.Nil(t, got.GetLastPositionAt())
}

func TestTripToProto_Completed(t *testing.T) {
	finished := at.Add(time.Hour)
	last := at.Add(30 * time.Minute)
	tr := trip.Trip{ID: uuid.New(), Status: trip.StatusCompleted, StartedAt: at, FinishedAt: &finished, LastPositionAt: &last}

	got := convert.TripToProto(tr)

	require.Equal(t, tripv1.TripStatus_TRIP_STATUS_COMPLETED, got.GetStatus())
	require.Equal(t, finished, got.GetFinishedAt().AsTime())
	require.Equal(t, last, got.GetLastPositionAt().AsTime())
}

func TestStatusToProto_Unknown(t *testing.T) {
	require.Equal(t, tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED, convert.StatusToProto("cancelled"))
}

func TestTimeToProto_Zero(t *testing.T) {
	require.Nil(t, convert.TimeToProto(time.Time{}))
	require.Nil(t, convert.OptionalTimeToProto(nil))

	zero := time.Time{}
	require.Nil(t, convert.OptionalTimeToProto(&zero))
}

func TestTimeFromProto(t *testing.T) {
	got, err := convert.TimeFromProto("recorded_at", timestamppb.New(at))
	require.NoError(t, err)
	require.Equal(t, at, got)
	require.Equal(t, time.UTC, got.Location())

	_, err = convert.TimeFromProto("recorded_at", nil)
	requireInvalidArgument(t, err)

	_, err = convert.TimeFromProto("recorded_at", &timestamppb.Timestamp{Seconds: 1, Nanos: 2_000_000_000})
	requireInvalidArgument(t, err)
}

func TestPointFromProto(t *testing.T) {
	got, err := convert.PointFromProto("start_point", &tripv1.Coordinates{Latitude: 59.9, Longitude: 30.3})
	require.NoError(t, err)
	require.Equal(t, trip.Point{Latitude: 59.9, Longitude: 30.3}, got)

	_, err = convert.PointFromProto("start_point", nil)
	requireInvalidArgument(t, err)
}

func TestPointRoundTrip(t *testing.T) {
	p := trip.Point{Latitude: -12.5, Longitude: 170.25}

	got, err := convert.PointFromProto("p", convert.PointToProto(p))

	require.NoError(t, err)
	require.Equal(t, p, got)
}

func TestUUID(t *testing.T) {
	id := uuid.New()

	got, err := convert.UUID("trip_id", id.String())
	require.NoError(t, err)
	require.Equal(t, id, got)

	for _, bad := range []string{"", "abc", "123e4567-e89b-12d3-a456"} {
		_, err := convert.UUID("trip_id", bad)
		requireInvalidArgument(t, err)
	}
}

func TestPositionToProto(t *testing.T) {
	p := position.Position{ID: 5, TripID: uuid.New(), Point: trip.Point{Latitude: 1, Longitude: 2}, RecordedAt: at}

	got := convert.PositionToProto(p)

	require.Equal(t, int64(5), got.GetId())
	require.Equal(t, p.TripID.String(), got.GetTripId())
	require.InDelta(t, 2.0, got.GetCoordinates().GetLongitude(), 1e-9)
	require.Equal(t, at, got.GetRecordedAt().AsTime())
}
