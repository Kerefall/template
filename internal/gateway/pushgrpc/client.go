// Package pushgrpc - gRPC-клиент Push Service (contracts/proto/push/v1/push.proto).
// Реализует тот же интерфейс, что и HTTP-клиент из работы 3
// (RequestPosition(ctx, driverID, tripID) error), поэтому воркеры и usecase
// про смену транспорта ничего не знают.
package pushgrpc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Kerefall/template/internal/generated/push/v1"
)

const instrumentationName = "github.com/Kerefall/template/internal/gateway/pushgrpc"

var (
	// ErrUnavailable - Push Service недоступен (UNAVAILABLE): сеть, рестарт, отказ.
	ErrUnavailable = errors.New("push service unavailable")
	// ErrDeadlineExceeded - не уложились в PUSH_REQUEST_TIMEOUT (DEADLINE_EXCEEDED).
	ErrDeadlineExceeded = errors.New("push service deadline exceeded")
	// ErrResourceExhausted - Push Service нас ограничивает (RESOURCE_EXHAUSTED).
	ErrResourceExhausted = errors.New("push service resource exhausted")
	// ErrRejected - запрос плохой (INVALID_ARGUMENT и прочие клиентские коды), повтор не поможет.
	ErrRejected = errors.New("push service rejected the request")
	// ErrFailed - прочие ошибки Push Service.
	ErrFailed = errors.New("push service failed")
)

// Client - гейтвей в Push Service по gRPC. Соединение создаётся один раз в New и
// переиспользуется всеми вызовами; одна попытка, без ретраев.
type Client struct {
	conn     *grpc.ClientConn
	client   pushv1.PushServiceClient
	timeout  time.Duration
	tracer   trace.Tracer
	duration metric.Float64Histogram
}

// New создаёт клиента. grpc.NewClient не ходит в сеть: соединение
// устанавливается лениво при первом вызове и само восстанавливается после
// обрыва, поэтому недоступный Push Service не мешает старту сервиса.
func New(addr string, timeout time.Duration) (*Client, error) {
	duration, err := otel.Meter(instrumentationName).Float64Histogram(
		"rpc.client.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of outbound gRPC calls."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		return nil, fmt.Errorf("create rpc.client.duration histogram: %w", err)
	}

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}

	return &Client{
		conn:     conn,
		client:   pushv1.NewPushServiceClient(conn),
		timeout:  timeout,
		tracer:   otel.Tracer(instrumentationName),
		duration: duration,
	}, nil
}

// newWithConn - для тестов: клиент поверх готового соединения.
func newWithConn(conn *grpc.ClientConn, timeout time.Duration) *Client {
	duration, _ := otel.Meter(instrumentationName).Float64Histogram("rpc.client.duration")

	return &Client{
		conn:     conn,
		client:   pushv1.NewPushServiceClient(conn),
		timeout:  timeout,
		tracer:   otel.Tracer(instrumentationName),
		duration: duration,
	}
}

// Close закрывает соединение.
func (c *Client) Close() {
	_ = c.conn.Close()
}

// RequestPosition просит устройство водителя прислать координату по поездке.
func (c *Client) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	const method = "/tripgo.push.v1.PushService/SendPush"

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	requestID := uuid.NewString()
	ctx, span := c.tracer.Start(ctx, "tripgo.push.v1.PushService/SendPush",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("rpc.system", "grpc"),
			attribute.String("rpc.service", "tripgo.push.v1.PushService"),
			attribute.String("rpc.method", "SendPush"),
			attribute.String("push.kind", pushv1.PushKind_PUSH_KIND_REQUEST_POSITION.String()),
			attribute.String("push.request_id", requestID),
		),
	)
	defer span.End()

	// Контекст трейса уходит соседу в метаданных (W3C TraceContext).
	md := metadata.MD{}
	otel.GetTextMapPropagator().Inject(ctx, metadataCarrier(md))
	ctx = metadata.NewOutgoingContext(ctx, md)

	start := time.Now()
	_, err := c.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId:   requestID,
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Title:       "Position requested",
		Body:        "Please send the current position of the trip",
		Data:        map[string]string{"trip_id": tripID.String()},
	})

	code := status.Code(err)
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", method),
		attribute.Int("rpc.grpc.status_code", int(code)),
	))
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))

	if err != nil {
		wrapped := classify(err)
		span.RecordError(wrapped)
		span.SetStatus(otelcodes.Error, code.String())

		return wrapped
	}

	return nil
}

// classify различает коды, на которые реагируют по-разному: недоступность,
// таймаут и ограничение нагрузки. Код попадает и в текст ошибки (его пишет в лог
// воркер), и в лейбл rpc.grpc.status_code метрики rpc.client.duration.
func classify(err error) error {
	st := status.Convert(err)

	var kind error
	switch st.Code() {
	case codes.Unavailable:
		kind = ErrUnavailable
	case codes.DeadlineExceeded:
		kind = ErrDeadlineExceeded
	case codes.ResourceExhausted:
		kind = ErrResourceExhausted
	case codes.InvalidArgument, codes.NotFound, codes.AlreadyExists, codes.FailedPrecondition,
		codes.PermissionDenied, codes.Unauthenticated, codes.OutOfRange:
		kind = ErrRejected
	default:
		kind = ErrFailed
	}

	return fmt.Errorf("%w: code=%s: %s", kind, st.Code(), st.Message())
}

type metadataCarrier metadata.MD

var _ propagation.TextMapCarrier = metadataCarrier(nil)

func (c metadataCarrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

func (c metadataCarrier) Set(key, value string) {
	metadata.MD(c).Set(key, value)
}

func (c metadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}

	return keys
}
