package positions_test

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.uber.org/goleak"

	"github.com/Kerefall/template/internal/domain/position"
	streams "github.com/Kerefall/template/internal/stream/positions"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func newHub(t *testing.T, buffer int) *streams.Hub {
	t.Helper()

	h, err := streams.New(buffer)
	require.NoError(t, err)

	return h
}

func pos(tripID uuid.UUID, id int64) position.Position {
	return position.Position{ID: id, TripID: tripID}
}

func TestPublish_AllSubscribersOfTripReceive(t *testing.T) {
	h := newHub(t, 4)
	tripID, other := uuid.New(), uuid.New()

	a, err := h.Subscribe(tripID)
	require.NoError(t, err)
	b, err := h.Subscribe(tripID)
	require.NoError(t, err)
	c, err := h.Subscribe(other)
	require.NoError(t, err)

	h.Publish(pos(tripID, 1))
	h.Publish(pos(tripID, 2))

	for _, s := range []*streams.Subscription{a, b} {
		require.Equal(t, int64(1), (<-s.C()).ID)
		require.Equal(t, int64(2), (<-s.C()).ID)
	}
	require.Empty(t, c.C(), "other trip's subscriber gets nothing")
	require.Equal(t, 3, h.Subscribers())
}

func TestCloseTrip_EndsStreamsWithTripFinished(t *testing.T) {
	h := newHub(t, 4)
	tripID := uuid.New()
	s, err := h.Subscribe(tripID)
	require.NoError(t, err)

	h.CloseTrip(tripID)

	<-s.Done()
	require.ErrorIs(t, s.Err(), streams.ErrTripFinished)
	_, ok := <-s.C()
	require.False(t, ok, "channel is closed")
	require.Zero(t, h.Subscribers())

	// Опоздавшая координата завершённой поездки никому не уходит и не паникует.
	h.Publish(pos(tripID, 3))
}

// Медленный подписчик отключается, когда переполняется его буфер, и не мешает
// остальным получать координаты.
func TestPublish_SlowSubscriberIsDisconnected(t *testing.T) {
	h := newHub(t, 2)
	tripID := uuid.New()
	slow, err := h.Subscribe(tripID)
	require.NoError(t, err)
	fast, err := h.Subscribe(tripID)
	require.NoError(t, err)

	for i := range int64(5) {
		h.Publish(pos(tripID, i))
		<-fast.C() // быстрый читает сразу
	}

	<-slow.Done()
	require.ErrorIs(t, slow.Err(), streams.ErrSlowSubscriber)
	require.Nil(t, fast.Err(), "fast subscriber is still connected")
	require.Equal(t, 1, h.Subscribers())
}

func TestUnsubscribe_IsIdempotent(t *testing.T) {
	h := newHub(t, 1)
	s, err := h.Subscribe(uuid.New())
	require.NoError(t, err)

	s.Unsubscribe()
	s.Unsubscribe()

	require.Zero(t, h.Subscribers())
	require.NoError(t, s.Err(), "own unsubscribe is not an error")
}

func TestClose_EndsAllAndRejectsNew(t *testing.T) {
	h := newHub(t, 1)
	s, err := h.Subscribe(uuid.New())
	require.NoError(t, err)

	h.Close()

	require.ErrorIs(t, s.Err(), streams.ErrHubClosed)
	_, err = h.Subscribe(uuid.New())
	require.ErrorIs(t, err, streams.ErrHubClosed)
}

// Параллельные публикации, подписки и отписки не гоняются (запускать с -race).
func TestConcurrentUse(t *testing.T) {
	h := newHub(t, 8)
	tripID := uuid.New()

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			s, err := h.Subscribe(tripID)
			if err != nil {
				return
			}
			for range 10 {
				h.Publish(pos(tripID, 1))
			}
			s.Unsubscribe()
		})
	}
	wg.Wait()
	h.CloseTrip(tripID)

	require.Zero(t, h.Subscribers())
}
