// Package kafka - клиент брокера (Redpanda, совместим с Kafka) на franz-go:
// продюсер и consumer-группа. Про бизнес-смысл сообщений ничего не знает:
// принимает и отдаёт model.Message.
package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kerefall/template/internal/model"
)

const instrumentationName = "github.com/Kerefall/template/internal/infra/kafka"

// Producer пишет сообщения в топики. Один клиент на весь сервис: и события, и DLQ.
type Producer struct {
	client   *kgo.Client
	timeout  time.Duration
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

// NewProducer создаёт продюсера. Подключение ленивое: недоступный брокер не
// мешает старту, публикация в это время возвращает ошибку по таймауту.
// acks=all и идемпотентный продюсер (по умолчанию в franz-go): подтверждённое
// сообщение не потеряется при смене лидера и не задублируется ретраем клиента.
func NewProducer(brokers []string, timeout time.Duration) (*Producer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.ProduceRequestTimeout(timeout),
		kgo.RecordDeliveryTimeout(timeout),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka producer: %w", err)
	}

	duration, err := otel.Meter(instrumentationName).Float64Histogram(
		"messaging.publish.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of publishing a message to a topic."),
		metric.WithExplicitBucketBoundaries(0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5),
	)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("create messaging.publish.duration histogram: %w", err)
	}

	return &Producer{
		client:   client,
		timeout:  timeout,
		tracer:   otel.Tracer(instrumentationName),
		duration: duration,
	}, nil
}

// Produce синхронно публикует сообщение и ждёт подтверждения брокера, но не
// дольше timeout. Создаёт спан publish и кладёт контекст трейса в заголовки
// сообщения (W3C TraceContext), чтобы потребитель продолжил трейс.
func (p *Producer) Produce(ctx context.Context, msg model.Message) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	ctx, span := p.tracer.Start(ctx, "publish "+msg.Topic,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.operation.type", "publish"),
			attribute.String("messaging.destination.name", msg.Topic),
		),
	)
	defer span.End()

	record := toRecord(msg)
	otel.GetTextMapPropagator().Inject(ctx, headerCarrier{record: record})

	start := time.Now()
	err := p.client.ProduceSync(ctx, record).FirstErr()
	p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("messaging.destination.name", msg.Topic),
	))

	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, "publish failed")

		return fmt.Errorf("publish to %s: %w", msg.Topic, err)
	}

	span.SetAttributes(
		attribute.Int("messaging.destination.partition.id", int(record.Partition)),
		attribute.Int64("messaging.kafka.offset", record.Offset),
	)

	return nil
}

// Close дожидается отправки буфера (в пределах ctx) и закрывает клиента.
func (p *Producer) Close(ctx context.Context) {
	_ = p.client.Flush(ctx)
	p.client.Close()
}

func toRecord(msg model.Message) *kgo.Record {
	headers := make([]kgo.RecordHeader, 0, len(msg.Headers))
	for _, h := range msg.Headers {
		headers = append(headers, kgo.RecordHeader{Key: h.Key, Value: []byte(h.Value)})
	}

	return &kgo.Record{
		Topic:   msg.Topic,
		Key:     msg.Key,
		Value:   msg.Value,
		Headers: headers,
	}
}

func fromRecord(r *kgo.Record) model.Message {
	headers := make([]model.Header, 0, len(r.Headers))
	for _, h := range r.Headers {
		headers = append(headers, model.Header{Key: h.Key, Value: string(h.Value)})
	}

	return model.Message{
		Topic:     r.Topic,
		Partition: r.Partition,
		Offset:    r.Offset,
		Key:       r.Key,
		Value:     r.Value,
		Headers:   headers,
		Timestamp: r.Timestamp,
	}
}

// headerCarrier - заголовки сообщения как носитель контекста трассировки.
type headerCarrier struct {
	record *kgo.Record
}

func (c headerCarrier) Get(key string) string {
	for _, h := range c.record.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}

	return ""
}

func (c headerCarrier) Set(key, value string) {
	for i, h := range c.record.Headers {
		if h.Key == key {
			c.record.Headers[i].Value = []byte(value)
			return
		}
	}
	c.record.Headers = append(c.record.Headers, kgo.RecordHeader{Key: key, Value: []byte(value)})
}

func (c headerCarrier) Keys() []string {
	keys := make([]string, 0, len(c.record.Headers))
	for _, h := range c.record.Headers {
		keys = append(keys, h.Key)
	}

	return keys
}
