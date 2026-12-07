// Package positions - рассылка сохранённых координат подписчикам поездки
// (WatchTripPositions). Работает в памяти процесса, своих горутин не держит:
// координату раздаёт тот, кто её сохранил, неблокирующей записью в буфер
// каждого подписчика.
package positions

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/Kerefall/template/internal/domain/position"
)

const meterName = "github.com/Kerefall/template/internal/stream/positions"

var (
	// ErrTripFinished - поездка завершена, координат больше не будет. Штатное
	// окончание потока.
	ErrTripFinished = errors.New("trip finished")
	// ErrSlowSubscriber - подписчик не успевал читать, его буфер переполнился.
	ErrSlowSubscriber = errors.New("subscriber is too slow, buffer overflow")
	// ErrHubClosed - сервис останавливается.
	ErrHubClosed = errors.New("position stream is shutting down")
)

// Subscription - подписка на координаты одной поездки. Координаты читаются из
// C(); когда подписка закрыта, Done() закрывается, а Err() говорит почему.
type Subscription struct {
	tripID uuid.UUID
	hub    *Hub
	ch     chan position.Position
	done   chan struct{}
	err    error // пишется один раз под hub.mu до close(done)
}

// C - координаты по мере сохранения.
func (s *Subscription) C() <-chan position.Position {
	return s.ch
}

// Done закрывается, когда подписка закончилась по любой причине.
func (s *Subscription) Done() <-chan struct{} {
	return s.done
}

// Err - причина окончания; nil, пока подписка жива или если её закрыл сам
// подписчик (Unsubscribe).
func (s *Subscription) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

// Unsubscribe отписывается. Безопасно вызывать несколько раз и после закрытия
// подписки хабом: подписчик, который отвалился, не оставляет следов.
func (s *Subscription) Unsubscribe() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.removeLocked(s, nil)
}

// Hub хранит подписчиков по поездкам.
type Hub struct {
	bufferSize int

	mu     sync.Mutex
	subs   map[uuid.UUID]map[*Subscription]struct{}
	count  int
	closed bool

	slow metric.Int64Counter
}

// New создаёт хаб. bufferSize - сколько координат ждут в буфере одного
// подписчика; кто отстал сильнее, отключается.
func New(bufferSize int) (*Hub, error) {
	h := &Hub{
		bufferSize: max(bufferSize, 1),
		subs:       make(map[uuid.UUID]map[*Subscription]struct{}),
	}

	meter := otel.Meter(meterName)

	var err error
	h.slow, err = meter.Int64Counter("tripgo.position_streams.slow_clients",
		metric.WithUnit("{subscriber}"),
		metric.WithDescription("Position stream subscribers disconnected because their buffer overflowed."),
	)
	if err != nil {
		return nil, fmt.Errorf("create slow clients counter: %w", err)
	}

	_, err = meter.Int64ObservableGauge("tripgo.position_streams.subscribers",
		metric.WithUnit("{subscriber}"),
		metric.WithDescription("Open position stream subscriptions."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(h.Subscribers()))
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("create subscribers gauge: %w", err)
	}

	return h, nil
}

// Subscribe подписывает на координаты поездки. У одной поездки может быть
// сколько угодно подписчиков, каждый получает каждую координату.
func (h *Hub) Subscribe(tripID uuid.UUID) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil, ErrHubClosed
	}

	s := &Subscription{
		tripID: tripID,
		hub:    h,
		ch:     make(chan position.Position, h.bufferSize),
		done:   make(chan struct{}),
	}

	if h.subs[tripID] == nil {
		h.subs[tripID] = make(map[*Subscription]struct{})
	}
	h.subs[tripID][s] = struct{}{}
	h.count++

	return s, nil
}

// Publish раздаёт координату подписчикам её поездки. Не блокируется: если
// буфер подписчика полон, подписчик отключается с ErrSlowSubscriber, и
// медленный клиент не тормозит ни сохранение координаты, ни остальных.
func (h *Hub) Publish(p position.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for s := range h.subs[p.TripID] {
		select {
		case s.ch <- p:
		default:
			h.removeLocked(s, ErrSlowSubscriber)
			h.slow.Add(context.Background(), 1)
		}
	}
}

// CloseTrip закрывает все подписки поездки: она завершена.
func (h *Hub) CloseTrip(tripID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for s := range h.subs[tripID] {
		h.removeLocked(s, ErrTripFinished)
	}
}

// Close закрывает все подписки (остановка сервиса) и запрещает новые.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.closed = true
	for _, subs := range h.subs {
		for s := range subs {
			h.removeLocked(s, ErrHubClosed)
		}
	}
}

// Subscribers - сколько подписок открыто сейчас.
func (h *Hub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.count
}

// removeLocked убирает подписку и закрывает её с причиной err. Каналы
// закрываются под тем же мьютексом, под которым в них пишет Publish, поэтому
// записи в закрытый канал быть не может.
func (h *Hub) removeLocked(s *Subscription, err error) {
	subs, ok := h.subs[s.tripID]
	if !ok {
		return
	}
	if _, ok := subs[s]; !ok {
		return
	}

	delete(subs, s)
	if len(subs) == 0 {
		delete(h.subs, s.tripID)
	}
	h.count--

	s.err = err
	close(s.done)
	close(s.ch)
}
