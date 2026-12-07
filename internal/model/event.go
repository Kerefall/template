package model

import (
	"time"

	"github.com/google/uuid"

	"github.com/Kerefall/template/internal/domain/trip"
)

// TripCompletedEvent - событие о завершении поездки. EventID генерируется один
// раз на событие, OccurredAt - когда событие сформировано.
type TripCompletedEvent struct {
	EventID    uuid.UUID
	Trip       trip.Trip
	OccurredAt time.Time
}

// Message - сообщение брокера без привязки к клиентской библиотеке.
type Message struct {
	Topic     string
	Partition int32
	Offset    int64
	Key       []byte
	Value     []byte
	Headers   []Header
	Timestamp time.Time
}

// Header - заголовок сообщения брокера.
type Header struct {
	Key   string
	Value string
}

// Header возвращает значение заголовка и признак, что он есть.
func (m Message) Header(key string) (string, bool) {
	for _, h := range m.Headers {
		if h.Key == key {
			return h.Value, true
		}
	}

	return "", false
}
