// Command sendcommand отправляет CreateTripCommand в trip.commands.v1 с
// контекстом трассировки, чтобы в Jaeger был виден весь путь команды одним
// трейсом: send-command -> publish -> process (trip-service) -> запросы в БД.
//
// Это инструмент для ручной проверки, а не часть сервиса. Пример:
//
//	go run ./cmd/sendcommand                 # одна корректная команда
//	go run ./cmd/sendcommand -repeat 2       # дубль: поездка создастся одна
//	go run ./cmd/sendcommand -invalid        # битое сообщение уйдёт в DLQ
//
// Брокер и топик берутся из BROKER_BROKERS и TRIP_COMMANDS_TOPIC, коллектор -
// из стандартных OTEL_*; service.name по умолчанию trip-command-sender.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kerefall/template/internal/infra/kafka"
	"github.com/Kerefall/template/internal/infra/telemetry"
	"github.com/Kerefall/template/internal/model"
)

const serviceName = "trip-command-sender"

type options struct {
	brokers   []string
	topic     string
	commandID uuid.UUID
	driverID  uuid.UUID
	userID    uuid.UUID
	price     int64
	repeat    int
	invalid   bool
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "sendcommand:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	opts, err := parseOptions(args)
	if err != nil {
		return err
	}

	ctx := context.Background()

	// Своё имя сервиса, чтобы в Jaeger отправитель отличался от trip-service.
	if os.Getenv("OTEL_SERVICE_NAME") == "" {
		if err := os.Setenv("OTEL_SERVICE_NAME", serviceName); err != nil {
			return err
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	tel, err := telemetry.Setup(ctx, log)
	if err != nil {
		return fmt.Errorf("setup telemetry: %w", err)
	}
	defer func() {
		// Спаны уходят пачками: без Shutdown последние не доедут до коллектора.
		shutdownCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
	}()

	producer, err := kafka.NewProducer(opts.brokers, 5*time.Second)
	if err != nil {
		return err
	}
	defer producer.Close(ctx)

	body, err := commandBody(opts)
	if err != nil {
		return err
	}

	// Корневой спан: Produce создаёт дочерний спан publish и кладёт его
	// traceparent в заголовки сообщения, consumer сервиса продолжает этот трейс.
	ctx, span := otel.Tracer(serviceName).Start(ctx, "send-command",
		trace.WithSpanKind(trace.SpanKindInternal),
		trace.WithAttributes(
			attribute.String("command_id", opts.commandID.String()),
			attribute.Int("repeat", opts.repeat),
			attribute.Bool("invalid", opts.invalid),
		),
	)
	defer span.End()

	for i := range opts.repeat {
		err := producer.Produce(ctx, model.Message{
			Topic:   opts.topic,
			Key:     []byte(opts.driverID.String()),
			Value:   body,
			Headers: []model.Header{{Key: "content-type", Value: "application/json"}},
		})
		if err != nil {
			span.RecordError(err)
			return fmt.Errorf("produce message %d: %w", i+1, err)
		}
	}

	_, _ = fmt.Fprintf(out, "sent %d message(s) to %s\ncommand_id: %s\ndriver_id:  %s\ntrace_id:   %s\n",
		opts.repeat, opts.topic, opts.commandID, opts.driverID, span.SpanContext().TraceID())

	return nil
}

func parseOptions(args []string) (options, error) {
	fs := flag.NewFlagSet("sendcommand", flag.ContinueOnError)

	brokers := fs.String("brokers", envOr("BROKER_BROKERS", "localhost:19092"), "comma-separated broker addresses")
	topic := fs.String("topic", envOr("TRIP_COMMANDS_TOPIC", "trip.commands.v1"), "commands topic")
	commandID := fs.String("command-id", "", "command_id (random by default; reuse it to send a duplicate)")
	driverID := fs.String("driver-id", "", "driver_id (random by default)")
	userID := fs.String("user-id", "", "user_id (random by default)")
	price := fs.Int64("price", 1450, "price in minor units")
	repeat := fs.Int("repeat", 1, "how many times to send the same message")
	invalid := fs.Bool("invalid", false, "send a message without required fields (goes to DLQ)")

	if err := fs.Parse(args); err != nil {
		return options{}, err
	}

	opts := options{topic: *topic, price: *price, repeat: *repeat, invalid: *invalid}
	for _, b := range strings.Split(*brokers, ",") {
		if b = strings.TrimSpace(b); b != "" {
			opts.brokers = append(opts.brokers, b)
		}
	}
	if len(opts.brokers) == 0 {
		return options{}, errors.New("no brokers given")
	}
	if opts.repeat < 1 {
		return options{}, errors.New("-repeat must be at least 1")
	}

	var err error
	if opts.commandID, err = uuidOrNew(*commandID); err != nil {
		return options{}, fmt.Errorf("-command-id: %w", err)
	}
	if opts.driverID, err = uuidOrNew(*driverID); err != nil {
		return options{}, fmt.Errorf("-driver-id: %w", err)
	}
	if opts.userID, err = uuidOrNew(*userID); err != nil {
		return options{}, fmt.Errorf("-user-id: %w", err)
	}

	return opts, nil
}

type point struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// commandBody собирает CreateTripCommand по contracts/events/README.md.
// С -invalid в нём нет driver_id и точек: сервис отправит его в DLQ.
func commandBody(opts options) ([]byte, error) {
	cmd := map[string]any{
		"command_id": opts.commandID,
		"user_id":    opts.userID,
		"price":      opts.price,
		"issued_at":  time.Now().UTC().Format(time.RFC3339),
	}
	if !opts.invalid {
		cmd["driver_id"] = opts.driverID
		cmd["start_point"] = point{Latitude: 59.9398, Longitude: 30.3146}
		cmd["end_point"] = point{Latitude: 59.9290, Longitude: 30.3626}
	}

	body, err := json.Marshal(cmd)
	if err != nil {
		return nil, fmt.Errorf("encode command: %w", err)
	}

	return body, nil
}

func uuidOrNew(s string) (uuid.UUID, error) {
	if s == "" {
		return uuid.New(), nil
	}

	return uuid.Parse(s)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}

	return fallback
}
