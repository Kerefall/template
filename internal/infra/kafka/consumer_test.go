package kafka

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"

	"github.com/Kerefall/template/internal/model"
)

// fakeHandler запоминает порядок обработки и падает на заданных оффсетах.
type fakeHandler struct {
	mu      sync.Mutex
	handled map[int32][]int64
	failOn  map[int64]bool
}

func (h *fakeHandler) Handle(_ context.Context, msg model.Message) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.failOn[msg.Offset] {
		return errors.New("dlq is unavailable")
	}
	h.handled[msg.Partition] = append(h.handled[msg.Partition], msg.Offset)

	return nil
}

const testTopic = "trip.commands.v1"

// rewindCall - на какой оффсет какой партиции откатили позицию чтения.
func rewindCall(partition int32, offset int64) string {
	return fmt.Sprintf("%d@%d", partition, offset)
}

type harness struct {
	c         *Consumer
	h         *fakeHandler
	rewinds   []string
	committed []*kgo.Record
}

func newHarness(failOn ...int64) *harness {
	hr := &harness{h: &fakeHandler{handled: map[int32][]int64{}, failOn: map[int64]bool{}}}
	for _, o := range failOn {
		hr.h.failOn[o] = true
	}

	var mu sync.Mutex
	hr.c = &Consumer{
		handler:     hr.h,
		log:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		tracer:      otel.Tracer("test"),
		concurrency: 2,
		lag:         map[int32]int64{},
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
		rewind: func(_ string, partition, _ int32, offset int64) {
			mu.Lock()
			defer mu.Unlock()
			hr.rewinds = append(hr.rewinds, rewindCall(partition, offset))
		},
		commit: func(_ context.Context, records ...*kgo.Record) error {
			hr.committed = append(hr.committed, records...)
			return nil
		},
	}

	return hr
}

func records(partition int32, offsets ...int64) []*kgo.Record {
	out := make([]*kgo.Record, 0, len(offsets))
	for _, o := range offsets {
		out = append(out, &kgo.Record{Topic: testTopic, Partition: partition, Offset: o})
	}

	return out
}

func fetches(partitions ...kgo.FetchPartition) kgo.Fetches {
	return kgo.Fetches{{Topics: []kgo.FetchTopic{{Topic: testTopic, Partitions: partitions}}}}
}

func committedOffsets(rs []*kgo.Record) map[int32]int64 {
	out := map[int32]int64{}
	for _, r := range rs {
		out[r.Partition] = r.Offset
	}

	return out
}

func TestProcessFetches_PartitionsInOrderAndCommitted(t *testing.T) {
	hr := newHarness()

	failed := hr.c.processFetches(fetches(
		kgo.FetchPartition{Partition: 0, HighWatermark: 13, Records: records(0, 10, 11, 12)},
		kgo.FetchPartition{Partition: 1, HighWatermark: 10, Records: records(1, 5, 6)},
	))

	require.False(t, failed)
	require.Equal(t, []int64{10, 11, 12}, hr.h.handled[0], "messages of one partition are processed in order")
	require.Equal(t, []int64{5, 6}, hr.h.handled[1])
	require.Equal(t, map[int32]int64{0: 12, 1: 6}, committedOffsets(hr.committed), "last processed offset of each partition is committed")
	require.Empty(t, hr.rewinds)
	// Лаг: high watermark минус следующий оффсет. Партиция 1 отстаёт на 3 сообщения.
	require.Equal(t, int64(3), hr.c.Lag())
}

// Сообщение, которое обработчик не смог обработать (даже в DLQ не положил),
// не коммитится: партиция откатывается на него, предыдущие коммитятся, а
// соседняя партиция обрабатывается как обычно.
func TestProcessFetches_FailureRewindsOnlyItsPartition(t *testing.T) {
	hr := newHarness(11)

	failed := hr.c.processFetches(fetches(
		kgo.FetchPartition{Partition: 0, HighWatermark: 13, Records: records(0, 10, 11, 12)},
		kgo.FetchPartition{Partition: 1, HighWatermark: 7, Records: records(1, 5, 6)},
	))

	require.True(t, failed)
	require.Equal(t, []int64{10}, hr.h.handled[0], "processing of the partition stops on the failed message")
	require.Equal(t, []int64{5, 6}, hr.h.handled[1], "other partitions are not blocked")
	require.Equal(t, []string{rewindCall(0, 11)}, hr.rewinds)
	require.Equal(t, map[int32]int64{0: 10, 1: 6}, committedOffsets(hr.committed))
}

func TestProcessFetches_FirstMessageFailsNothingCommitted(t *testing.T) {
	hr := newHarness(10)

	hr.c.processFetches(fetches(kgo.FetchPartition{Partition: 0, Records: records(0, 10, 11)}))

	require.Empty(t, hr.committed)
	require.Equal(t, []string{rewindCall(0, 10)}, hr.rewinds)
}

// При остановке текущее сообщение дорабатывается, следующие не берутся.
func TestProcessPartition_StopsBetweenMessages(t *testing.T) {
	hr := newHarness()
	close(hr.c.stop)

	last, ok := hr.c.processPartition(records(0, 10, 11))

	require.True(t, ok)
	require.Nil(t, last)
	require.Empty(t, hr.h.handled[0])
	require.Equal(t, []string{rewindCall(0, 10)}, hr.rewinds)
}

func TestForgetPartitions(t *testing.T) {
	hr := newHarness()
	hr.c.setLag(0, 5)
	hr.c.setLag(1, 7)

	hr.c.forgetPartitions(context.Background(), nil, map[string][]int32{testTopic: {1}})

	require.Equal(t, int64(5), hr.c.Lag())
}
