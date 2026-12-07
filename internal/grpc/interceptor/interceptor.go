// Package interceptor - unary interceptor'ы gRPC-сервера: трассировка,
// логирование, метрики и recover.
//
// Порядок в цепочке (и для unary, и для потоков):
// Tracing -> Logging -> Metrics -> Recover -> хендлер.
// Recover стоит ближе всех к хендлеру: паника превращается в INTERNAL раньше,
// чем до неё дойдут остальные, поэтому спан, лог и метрика видят настоящий код
// ответа, а не прерванный вызов.
package interceptor

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const instrumentationName = "github.com/Kerefall/template/internal/grpc/interceptor"

// Chain собирает обязательные interceptor'ы в правильном порядке - для unary
// и для streaming-вызовов (WatchTripPositions).
func Chain(log *slog.Logger) ([]grpc.ServerOption, error) {
	metrics, err := Metrics()
	if err != nil {
		return nil, err
	}
	streamMetrics, err := StreamMetrics()
	if err != nil {
		return nil, err
	}

	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(Tracing(), Logging(log), metrics, Recover(log)),
		grpc.ChainStreamInterceptor(StreamTracing(), StreamLogging(log), streamMetrics, StreamRecover(log)),
	}, nil
}

// contextStream подменяет контекст потока: так спан из StreamTracing доходит
// до хендлера.
type contextStream struct {
	grpc.ServerStream

	ctx context.Context
}

func (s contextStream) Context() context.Context {
	return s.ctx
}

// StreamRecover - Recover для потоковых вызовов.
func StreamRecover(log *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if rec := recover(); rec != nil {
				log.ErrorContext(ss.Context(), "panic recovered",
					"rpc.method", info.FullMethod,
					"panic", fmt.Sprint(rec),
					"stack", string(debug.Stack()),
				)
				err = status.Error(codes.Internal, "internal error")
			}
		}()

		return handler(srv, ss)
	}
}

// StreamTracing - серверный спан на весь поток, от подписки до закрытия.
func StreamTracing() grpc.StreamServerInterceptor {
	tracer := otel.Tracer(instrumentationName)

	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		md, _ := metadata.FromIncomingContext(ss.Context())
		ctx := otel.GetTextMapPropagator().Extract(ss.Context(), MetadataCarrier(md))

		service, method := splitMethod(info.FullMethod)
		ctx, span := tracer.Start(ctx, strings.TrimPrefix(info.FullMethod, "/"),
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("rpc.system", "grpc"),
				attribute.String("rpc.service", service),
				attribute.String("rpc.method", method),
			),
		)
		defer span.End()

		err := handler(srv, contextStream{ServerStream: ss, ctx: ctx})

		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
		if isServerError(code) {
			span.SetStatus(otelcodes.Error, code.String())
			span.SetAttributes(attribute.String("error.type", code.String()))
		}

		return err
	}
}

// StreamLogging - одна запись на поток, когда он закрылся.
func StreamLogging(log *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, ss)
		code := status.Code(err)

		level := slog.LevelInfo
		if isServerError(code) {
			level = slog.LevelError
		}
		log.Log(ss.Context(), level, "rpc stream closed",
			"rpc.method", info.FullMethod,
			"rpc.grpc.status_code", code.String(),
			"duration_ms", time.Since(start).Milliseconds(),
		)

		return err
	}
}

// StreamMetrics - rpc.server.duration для потоков (длительность всего потока).
func StreamMetrics() (grpc.StreamServerInterceptor, error) {
	duration, err := serverDuration()
	if err != nil {
		return nil, err
	}

	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, ss)

		duration.Record(ss.Context(), time.Since(start).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", info.FullMethod),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))

		return err
	}, nil
}

// Recover ловит панику хендлера, пишет её в лог со стектрейсом и отдаёт
// INTERNAL. Процесс при этом не падает.
func Recover(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if rec := recover(); rec != nil {
				log.ErrorContext(ctx, "panic recovered",
					"rpc.method", info.FullMethod,
					"panic", fmt.Sprint(rec),
					"stack", string(debug.Stack()),
				)
				resp, err = nil, status.Error(codes.Internal, "internal error")
			}
		}()

		return handler(ctx, req)
	}
}

// Tracing создаёт серверный спан на вызов и продолжает трейс из метаданных
// (W3C TraceContext). Имя спана - полное имя метода, например
// tripgo.trip.v1.TripService/GetTrip.
func Tracing() grpc.UnaryServerInterceptor {
	tracer := otel.Tracer(instrumentationName)

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		md, _ := metadata.FromIncomingContext(ctx)
		ctx = otel.GetTextMapPropagator().Extract(ctx, MetadataCarrier(md))

		service, method := splitMethod(info.FullMethod)
		ctx, span := tracer.Start(ctx, strings.TrimPrefix(info.FullMethod, "/"),
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("rpc.system", "grpc"),
				attribute.String("rpc.service", service),
				attribute.String("rpc.method", method),
			),
		)
		defer span.End()

		resp, err := handler(ctx, req)

		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))
		if isServerError(code) {
			span.SetStatus(otelcodes.Error, code.String())
			span.SetAttributes(attribute.String("error.type", code.String()))
		}

		return resp, err
	}
}

// Logging пишет одну запись на вызов: метод, код, длительность. Info для
// успешных и клиентских ошибок, Error - только для серверных. Тела запроса и
// ответа не логируются.
func Logging(log *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)
		code := status.Code(err)

		level := slog.LevelInfo
		if isServerError(code) {
			level = slog.LevelError
		}
		log.Log(ctx, level, "rpc handled",
			"rpc.method", info.FullMethod,
			"rpc.grpc.status_code", code.String(),
			"duration_ms", time.Since(start).Milliseconds(),
		)

		return resp, err
	}
}

// Metrics считает rpc.server.duration с лейблами rpc.method и
// rpc.grpc.status_code. Метод - из фиксированного набора, кардинальность
// ограничена.
func Metrics() (grpc.UnaryServerInterceptor, error) {
	duration, err := serverDuration()
	if err != nil {
		return nil, err
	}

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		resp, err := handler(ctx, req)

		duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", info.FullMethod),
			attribute.Int("rpc.grpc.status_code", int(status.Code(err))),
		))

		return resp, err
	}, nil
}

// serverDuration - гистограмма rpc.server.duration, общая для unary и потоков.
func serverDuration() (metric.Float64Histogram, error) {
	duration, err := otel.Meter(instrumentationName).Float64Histogram(
		"rpc.server.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of inbound gRPC calls."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10),
	)
	if err != nil {
		return nil, fmt.Errorf("create rpc.server.duration histogram: %w", err)
	}

	return duration, nil
}

// isServerError - коды, которые означают проблему на нашей стороне.
func isServerError(code codes.Code) bool {
	switch code {
	case codes.Internal, codes.Unknown, codes.DataLoss, codes.Unimplemented, codes.Unavailable, codes.DeadlineExceeded:
		return true
	default:
		return false
	}
}

// splitMethod делит "/pkg.Service/Method" на сервис и метод.
func splitMethod(fullMethod string) (service, method string) {
	name := strings.TrimPrefix(fullMethod, "/")
	if i := strings.LastIndex(name, "/"); i >= 0 {
		return name[:i], name[i+1:]
	}

	return "", name
}

// MetadataCarrier - метаданные gRPC как носитель контекста трассировки.
type MetadataCarrier metadata.MD

var _ propagation.TextMapCarrier = MetadataCarrier(nil)

func (c MetadataCarrier) Get(key string) string {
	values := metadata.MD(c).Get(key)
	if len(values) == 0 {
		return ""
	}

	return values[0]
}

func (c MetadataCarrier) Set(key, value string) {
	metadata.MD(c).Set(key, value)
}

func (c MetadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}

	return keys
}
