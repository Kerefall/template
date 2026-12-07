package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr                string
	LogLevel                string
	ShutdownTimeout         time.Duration
	DatabaseURL             string
	DatabaseMaxConns        int32
	DatabaseMinConns        int32
	DatabaseMaxConnLifetime time.Duration
	DatabaseConnectTimeout  time.Duration
	DatabaseQueryTimeout    time.Duration

	HTTPReadTimeout       time.Duration
	HTTPReadHeaderTimeout time.Duration
	HTTPWriteTimeout      time.Duration
	HTTPIdleTimeout       time.Duration

	// Опрос устаревших поездок.
	PositionCheckInterval time.Duration
	PositionStaleAfter    time.Duration
	PositionWorkers       int
	PositionQueueSize     int
	PositionScanBatchSize int
	// PositionStreamBufferSize - буфер одного подписчика WatchTripPositions.
	PositionStreamBufferSize int
	PushHTTPURL              string
	PushRequestTimeout       time.Duration

	// gRPC и брокер (работа 4).
	GRPCAddr string
	// PushTransport - через что ходим в Push Service: grpc (по умолчанию) или http.
	PushTransport        string
	PushGRPCAddr         string
	BrokerBrokers        []string
	BrokerPublishTimeout time.Duration
	TripEventsTopic      string
	TripCommandsTopic    string
	TripCommandsDLQTopic string
	ConsumerGroup        string
	ConsumerConcurrency  int
}

// Транспорты Push Service.
const (
	PushTransportGRPC = "grpc"
	PushTransportHTTP = "http"
)

func (c Config) validate() error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("HTTP_ADDR must not be empty")
	}
	if c.LogLevel == "" {
		return fmt.Errorf("LOG_LEVEL must not be empty")
	}
	if c.DatabaseURL == "" {
		return fmt.Errorf("DATABASE_URL must not be empty")
	}
	if c.ShutdownTimeout <= 0 {
		return fmt.Errorf("SHUTDOWN_TIMEOUT must be positive")
	}
	if c.DatabaseMaxConns <= 0 {
		return fmt.Errorf("DATABASE_MAX_CONNS must be positive")
	}
	if c.DatabaseMinConns < 0 || c.DatabaseMinConns > c.DatabaseMaxConns {
		return fmt.Errorf("DATABASE_MIN_CONNS must be between 0 and DATABASE_MAX_CONNS")
	}
	if c.DatabaseMaxConnLifetime <= 0 {
		return fmt.Errorf("DATABASE_MAX_CONN_LIFETIME must be positive")
	}
	if c.DatabaseConnectTimeout <= 0 {
		return fmt.Errorf("DATABASE_CONNECT_TIMEOUT must be positive")
	}
	if c.DatabaseQueryTimeout <= 0 {
		return fmt.Errorf("DATABASE_QUERY_TIMEOUT must be positive")
	}
	if c.HTTPReadTimeout <= 0 {
		return fmt.Errorf("HTTP_READ_TIMEOUT must be positive")
	}
	if c.HTTPReadHeaderTimeout <= 0 {
		return fmt.Errorf("HTTP_READ_HEADER_TIMEOUT must be positive")
	}
	if c.HTTPWriteTimeout <= 0 {
		return fmt.Errorf("HTTP_WRITE_TIMEOUT must be positive")
	}
	if c.HTTPIdleTimeout <= 0 {
		return fmt.Errorf("HTTP_IDLE_TIMEOUT must be positive")
	}

	if c.PositionCheckInterval <= 0 {
		return fmt.Errorf("POSITION_CHECK_INTERVAL must be positive")
	}
	if c.PositionStaleAfter <= 0 {
		return fmt.Errorf("POSITION_STALE_AFTER must be positive")
	}
	if c.PositionWorkers <= 0 {
		return fmt.Errorf("POSITION_WORKERS must be positive")
	}
	if c.PositionQueueSize <= 0 {
		return fmt.Errorf("POSITION_QUEUE_SIZE must be positive")
	}
	if c.PositionScanBatchSize <= 0 {
		return fmt.Errorf("POSITION_SCAN_BATCH_SIZE must be positive")
	}
	if c.PositionStreamBufferSize <= 0 {
		return fmt.Errorf("POSITION_STREAM_BUFFER_SIZE must be positive")
	}
	switch c.PushTransport {
	case PushTransportGRPC:
		if c.PushGRPCAddr == "" {
			return fmt.Errorf("PUSH_GRPC_ADDR must not be empty")
		}
	case PushTransportHTTP:
		if c.PushHTTPURL == "" {
			return fmt.Errorf("PUSH_HTTP_URL must not be empty")
		}
	default:
		return fmt.Errorf("PUSH_TRANSPORT must be %q or %q", PushTransportGRPC, PushTransportHTTP)
	}
	if c.PushRequestTimeout <= 0 {
		return fmt.Errorf("PUSH_REQUEST_TIMEOUT must be positive")
	}

	return c.validateBroker()
}

func (c Config) validateBroker() error {
	if c.GRPCAddr == "" {
		return fmt.Errorf("GRPC_ADDR must not be empty")
	}
	if len(c.BrokerBrokers) == 0 {
		return fmt.Errorf("BROKER_BROKERS must not be empty")
	}
	if c.BrokerPublishTimeout <= 0 {
		return fmt.Errorf("BROKER_PUBLISH_TIMEOUT must be positive")
	}
	if c.TripEventsTopic == "" || c.TripCommandsTopic == "" || c.TripCommandsDLQTopic == "" {
		return fmt.Errorf("TRIP_EVENTS_TOPIC, TRIP_COMMANDS_TOPIC and TRIP_COMMANDS_DLQ_TOPIC must not be empty")
	}
	if c.TripCommandsTopic == c.TripCommandsDLQTopic {
		return fmt.Errorf("TRIP_COMMANDS_DLQ_TOPIC must differ from TRIP_COMMANDS_TOPIC")
	}
	if c.ConsumerGroup == "" {
		return fmt.Errorf("CONSUMER_GROUP must not be empty")
	}
	if c.ConsumerConcurrency <= 0 {
		return fmt.Errorf("CONSUMER_CONCURRENCY must be positive")
	}

	return nil
}

func LoadConfig() (Config, error) {
	cfg := Config{}

	value, ok := os.LookupEnv("HTTP_ADDR")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable HTTP_ADDR is not set")
	}
	cfg.HTTPAddr = value

	value, ok = os.LookupEnv("LOG_LEVEL")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable LOG_LEVEL is not set")
	}
	cfg.LogLevel = value

	value, ok = os.LookupEnv("SHUTDOWN_TIMEOUT")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable SHUTDOWN_TIMEOUT is not set")
	}

	shutdownTimeout, err := time.ParseDuration(value)
	if err != nil {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT: %w", err)
	}
	cfg.ShutdownTimeout = shutdownTimeout

	value, ok = os.LookupEnv("DATABASE_URL")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_URL is not set")
	}
	cfg.DatabaseURL = value

	value, ok = os.LookupEnv("DATABASE_MAX_CONNS")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_MAX_CONNS is not set")
	}

	maxConns, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		return Config{}, fmt.Errorf("invalid DATABASE_MAX_CONNS: %w", err)
	}
	cfg.DatabaseMaxConns = int32(maxConns)

	value, ok = os.LookupEnv("DATABASE_MIN_CONNS")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_MIN_CONNS is not set")
	}

	databaseMinConns, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		return Config{}, fmt.Errorf("invalid DATABASE_MIN_CONNS: %w", err)
	}
	cfg.DatabaseMinConns = int32(databaseMinConns)

	value, ok = os.LookupEnv("DATABASE_MAX_CONN_LIFETIME")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_MAX_CONN_LIFETIME is not set")
	}

	databaseMaxConnLifetime, err := time.ParseDuration(value)
	if err != nil {
		return Config{}, fmt.Errorf("invalid DATABASE_MAX_CONN_LIFETIME: %w", err)
	}
	cfg.DatabaseMaxConnLifetime = databaseMaxConnLifetime

	value, ok = os.LookupEnv("DATABASE_CONNECT_TIMEOUT")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_CONNECT_TIMEOUT is not set")
	}

	databaseConnectTimeout, err := time.ParseDuration(value)
	if err != nil {
		return Config{}, fmt.Errorf("invalid DATABASE_CONNECT_TIMEOUT: %w", err)
	}
	cfg.DatabaseConnectTimeout = databaseConnectTimeout

	value, ok = os.LookupEnv("DATABASE_QUERY_TIMEOUT")
	if !ok {
		return Config{}, fmt.Errorf("required environment variable DATABASE_QUERY_TIMEOUT is not set")
	}

	databaseQueryTimeout, err := time.ParseDuration(value)
	if err != nil {
		return Config{}, fmt.Errorf("invalid DATABASE_QUERY_TIMEOUT: %w", err)
	}
	cfg.DatabaseQueryTimeout = databaseQueryTimeout

	// Таймауты HTTP-сервера необязательны: у них есть безопасные значения по умолчанию,
	// потому что tripgoctl кладёт в .env только переменные базы и сервера
	if cfg.HTTPReadTimeout, err = optionalDuration("HTTP_READ_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPReadHeaderTimeout, err = optionalDuration("HTTP_READ_HEADER_TIMEOUT", 5*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPWriteTimeout, err = optionalDuration("HTTP_WRITE_TIMEOUT", 10*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.HTTPIdleTimeout, err = optionalDuration("HTTP_IDLE_TIMEOUT", 60*time.Second); err != nil {
		return Config{}, err
	}

	// Параметры опроса необязательны: у них есть значения по умолчанию из задания.
	if cfg.PositionCheckInterval, err = optionalDuration("POSITION_CHECK_INTERVAL", 30*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.PositionStaleAfter, err = optionalDuration("POSITION_STALE_AFTER", 60*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.PositionWorkers, err = optionalInt("POSITION_WORKERS", 4); err != nil {
		return Config{}, err
	}
	if cfg.PositionQueueSize, err = optionalInt("POSITION_QUEUE_SIZE", 100); err != nil {
		return Config{}, err
	}
	if cfg.PositionScanBatchSize, err = optionalInt("POSITION_SCAN_BATCH_SIZE", 100); err != nil {
		return Config{}, err
	}
	if cfg.PositionStreamBufferSize, err = optionalInt("POSITION_STREAM_BUFFER_SIZE", 64); err != nil {
		return Config{}, err
	}
	if cfg.PushRequestTimeout, err = optionalDuration("PUSH_REQUEST_TIMEOUT", time.Second); err != nil {
		return Config{}, err
	}

	// Push Service: по умолчанию gRPC (работа 4). Адрес выбранного транспорта
	// tripgoctl кладёт в .env, без него сервис не стартует (проверяет validate).
	cfg.PushTransport = optionalString("PUSH_TRANSPORT", PushTransportGRPC)
	cfg.PushHTTPURL = os.Getenv("PUSH_HTTP_URL")
	cfg.PushGRPCAddr = os.Getenv("PUSH_GRPC_ADDR")

	if err := loadBroker(&cfg); err != nil {
		return Config{}, err
	}

	if err := cfg.validate(); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

// loadBroker читает настройки gRPC-сервера и брокера. Адрес брокера приходит из
// .env от tripgoctl и обязателен, остальное - со значениями по умолчанию из задания.
func loadBroker(cfg *Config) error {
	var err error

	cfg.GRPCAddr = optionalString("GRPC_ADDR", ":9091")
	cfg.TripEventsTopic = optionalString("TRIP_EVENTS_TOPIC", "trip.events.v1")
	cfg.TripCommandsTopic = optionalString("TRIP_COMMANDS_TOPIC", "trip.commands.v1")
	cfg.TripCommandsDLQTopic = optionalString("TRIP_COMMANDS_DLQ_TOPIC", "trip.commands.v1.dlq")
	cfg.ConsumerGroup = optionalString("CONSUMER_GROUP", "trip-service")

	if cfg.ConsumerConcurrency, err = optionalInt("CONSUMER_CONCURRENCY", 4); err != nil {
		return err
	}
	if cfg.BrokerPublishTimeout, err = optionalDuration("BROKER_PUBLISH_TIMEOUT", 2*time.Second); err != nil {
		return err
	}

	value, ok := os.LookupEnv("BROKER_BROKERS")
	if !ok {
		return fmt.Errorf("required environment variable BROKER_BROKERS is not set")
	}
	for _, broker := range strings.Split(value, ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			cfg.BrokerBrokers = append(cfg.BrokerBrokers, broker)
		}
	}

	return nil
}

// optionalString читает строку из окружения; если переменной нет или она
// пустая, возвращает значение по умолчанию.
func optionalString(key, def string) string {
	if value, ok := os.LookupEnv(key); ok && value != "" {
		return value
	}

	return def
}

// optionalDuration читает длительность из окружения; если переменной нет
// или она пустая, возвращает значение по умолчанию
func optionalDuration(key string, def time.Duration) (time.Duration, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return def, nil
	}

	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", key, err)
	}

	return d, nil
}

// optionalInt читает целое число из окружения; если переменной нет или она
// пустая, возвращает значение по умолчанию.
func optionalInt(key string, def int) (int, error) {
	value, ok := os.LookupEnv(key)
	if !ok || value == "" {
		return def, nil
	}

	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid %s: %w", key, err)
	}

	return n, nil
}
