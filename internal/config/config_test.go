package config

import (
	"os"
	"testing"
	"time"
)

func setRequiredEnv(t *testing.T) {
	t.Helper()

	t.Setenv("HTTP_ADDR", ":8080")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("DATABASE_URL", "test-database-url")
	t.Setenv("SHUTDOWN_TIMEOUT", "10s")
	t.Setenv("DATABASE_MAX_CONNS", "10")
	t.Setenv("DATABASE_MIN_CONNS", "2")
	t.Setenv("DATABASE_MAX_CONN_LIFETIME", "30m")
	t.Setenv("DATABASE_CONNECT_TIMEOUT", "5s")
	t.Setenv("DATABASE_QUERY_TIMEOUT", "3s")
	t.Setenv("PUSH_HTTP_URL", "http://localhost:9000")
	t.Setenv("PUSH_GRPC_ADDR", "localhost:9095")
	t.Setenv("BROKER_BROKERS", "localhost:19092")
}

func TestLoadConfig(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("HTTP_READ_TIMEOUT", "11s")
	t.Setenv("HTTP_READ_HEADER_TIMEOUT", "6s")
	t.Setenv("HTTP_WRITE_TIMEOUT", "12s")
	t.Setenv("HTTP_IDLE_TIMEOUT", "70s")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.HTTPAddr != ":8080" {
		t.Errorf("expected HTTP_ADDR to be :8080, got %s", cfg.HTTPAddr)
	}
	if cfg.DatabaseMaxConns != 10 {
		t.Errorf("expected DatabaseMaxConns to be 10, got %d", cfg.DatabaseMaxConns)
	}
	if cfg.HTTPReadTimeout != 11*time.Second {
		t.Errorf("expected HTTPReadTimeout to be 11s, got %s", cfg.HTTPReadTimeout)
	}
	if cfg.HTTPIdleTimeout != 70*time.Second {
		t.Errorf("expected HTTPIdleTimeout to be 70s, got %s", cfg.HTTPIdleTimeout)
	}
}

func TestLoadConfigHTTPTimeoutDefaults(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.HTTPReadTimeout != 10*time.Second ||
		cfg.HTTPReadHeaderTimeout != 5*time.Second ||
		cfg.HTTPWriteTimeout != 10*time.Second ||
		cfg.HTTPIdleTimeout != 60*time.Second {
		t.Errorf("unexpected default HTTP timeouts: %+v", cfg)
	}
}

func TestLoadConfigMissingRequired(t *testing.T) {
	setRequiredEnv(t)
	if err := os.Unsetenv("DATABASE_URL"); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when DATABASE_URL is not set")
	}
}

func TestLoadConfigInvalidValues(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("DATABASE_MIN_CONNS", "20")

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when DATABASE_MIN_CONNS > DATABASE_MAX_CONNS")
	}
}

func TestLoadConfigPositionDefaults(t *testing.T) {
	setRequiredEnv(t)

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.PositionCheckInterval != 30*time.Second ||
		cfg.PositionStaleAfter != 60*time.Second ||
		cfg.PositionWorkers != 4 ||
		cfg.PositionQueueSize != 100 ||
		cfg.PositionScanBatchSize != 100 ||
		cfg.PositionStreamBufferSize != 64 ||
		cfg.PushRequestTimeout != time.Second {
		t.Errorf("unexpected default position settings: %+v", cfg)
	}
}

func TestLoadConfigPositionOverrides(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("POSITION_WORKERS", "8")
	t.Setenv("POSITION_QUEUE_SIZE", "10")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.PositionWorkers != 8 || cfg.PositionQueueSize != 10 {
		t.Errorf("overrides were not applied: %+v", cfg)
	}
}

func TestLoadConfigInvalidPositionValues(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("POSITION_WORKERS", "0")

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when POSITION_WORKERS is zero")
	}
}

func TestLoadConfigMissingPushURL(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PUSH_TRANSPORT", "http")
	if err := os.Unsetenv("PUSH_HTTP_URL"); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when PUSH_TRANSPORT=http and PUSH_HTTP_URL is not set")
	}
}

func TestLoadConfigMissingPushGRPCAddr(t *testing.T) {
	setRequiredEnv(t)
	if err := os.Unsetenv("PUSH_GRPC_ADDR"); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when PUSH_GRPC_ADDR is not set (grpc is the default transport)")
	}
}

func TestLoadConfigUnknownPushTransport(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("PUSH_TRANSPORT", "smoke-signals")

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error for an unknown PUSH_TRANSPORT")
	}
}

func TestLoadConfigBrokerDefaults(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("BROKER_BROKERS", "a:1, b:2")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.PushTransport != PushTransportGRPC ||
		cfg.GRPCAddr != ":9091" ||
		len(cfg.BrokerBrokers) != 2 || cfg.BrokerBrokers[1] != "b:2" ||
		cfg.TripEventsTopic != "trip.events.v1" ||
		cfg.TripCommandsTopic != "trip.commands.v1" ||
		cfg.TripCommandsDLQTopic != "trip.commands.v1.dlq" ||
		cfg.ConsumerGroup != "trip-service" ||
		cfg.ConsumerConcurrency != 4 ||
		cfg.BrokerPublishTimeout != 2*time.Second {
		t.Errorf("unexpected broker settings: %+v", cfg)
	}
}

func TestLoadConfigMissingBrokers(t *testing.T) {
	setRequiredEnv(t)
	if err := os.Unsetenv("BROKER_BROKERS"); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when BROKER_BROKERS is not set")
	}
}

func TestLoadConfigInvalidStreamBuffer(t *testing.T) {
	setRequiredEnv(t)
	t.Setenv("POSITION_STREAM_BUFFER_SIZE", "0")

	if _, err := LoadConfig(); err == nil {
		t.Fatal("expected an error when POSITION_STREAM_BUFFER_SIZE is zero")
	}
}
