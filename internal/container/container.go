// Package container создаёт все зависимости сервиса и связывает их между
// собой. Это единственное место, где встречаются конкретные реализации:
// пул базы, репозитории, клиенты брокера и Push Service, телеметрия. usecase,
// хендлеры и обработчики сообщений знают только интерфейсы.
package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Kerefall/template/internal/config"
	"github.com/Kerefall/template/internal/consumer/tripcommands"
	"github.com/Kerefall/template/internal/gateway/push"
	"github.com/Kerefall/template/internal/gateway/pushgrpc"
	tripv1 "github.com/Kerefall/template/internal/generated/trip/v1"
	grpcserver "github.com/Kerefall/template/internal/grpc/server"
	addpositiongrpc "github.com/Kerefall/template/internal/grpc/trip/addposition"
	creategrpc "github.com/Kerefall/template/internal/grpc/trip/create"
	finishgrpc "github.com/Kerefall/template/internal/grpc/trip/finish"
	getgrpc "github.com/Kerefall/template/internal/grpc/trip/get"
	listpositionsgrpc "github.com/Kerefall/template/internal/grpc/trip/listpositions"
	watchpositionsgrpc "github.com/Kerefall/template/internal/grpc/trip/watchpositions"
	"github.com/Kerefall/template/internal/http/health"
	listhttp "github.com/Kerefall/template/internal/http/position/list"
	savehttp "github.com/Kerefall/template/internal/http/position/save"
	"github.com/Kerefall/template/internal/http/ready"
	"github.com/Kerefall/template/internal/http/router"
	createhttp "github.com/Kerefall/template/internal/http/trip/create"
	finishhttp "github.com/Kerefall/template/internal/http/trip/finish"
	gethttp "github.com/Kerefall/template/internal/http/trip/get"
	"github.com/Kerefall/template/internal/infra/kafka"
	"github.com/Kerefall/template/internal/infra/postgres"
	"github.com/Kerefall/template/internal/infra/postgres/transaction"
	"github.com/Kerefall/template/internal/infra/telemetry"
	"github.com/Kerefall/template/internal/producer/tripevents"
	triprepo "github.com/Kerefall/template/internal/repository/trip"
	streams "github.com/Kerefall/template/internal/stream/positions"
	listuc "github.com/Kerefall/template/internal/usecase/position/list"
	saveuc "github.com/Kerefall/template/internal/usecase/position/save"
	watchuc "github.com/Kerefall/template/internal/usecase/position/watch"
	createuc "github.com/Kerefall/template/internal/usecase/trip/create"
	finishuc "github.com/Kerefall/template/internal/usecase/trip/finish"
	getuc "github.com/Kerefall/template/internal/usecase/trip/get"
	"github.com/Kerefall/template/internal/worker/positions"
)

// pushGateway - любая реализация гейтвея Push Service (HTTP или gRPC).
// Воркерам нужен только RequestPosition, контейнеру ещё и Close.
type pushGateway interface {
	RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error
	Close()
}

type Container struct {
	cfg       config.Config
	logger    *slog.Logger
	telemetry *telemetry.Telemetry
	pool      *pgxpool.Pool
	server    *http.Server
	grpc      *grpc.Server
	grpcLis   net.Listener
	push      pushGateway
	positions *positions.Component
	streams   *streams.Hub
	producer  *kafka.Producer
	consumer  *kafka.Consumer
}

// now отдаёт время в UTC с точностью до микросекунд: так оно хранится в PostgreSQL.
func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

// usecases - сценарии, общие для всех транспортов: HTTP, gRPC и брокера.
type usecases struct {
	create        *createuc.UseCase
	get           *getuc.UseCase
	finish        *finishuc.UseCase
	savePosition  *saveuc.UseCase
	listPositions *listuc.UseCase
	watch         *watchuc.UseCase
}

func New(ctx context.Context, cfg config.Config) (c *Container, err error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		return nil, fmt.Errorf("invalid LOG_LEVEL: %w", err)
	}

	serviceName, err := telemetry.ServiceName(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve service name: %w", err)
	}
	logger := telemetry.NewLogger(level, serviceName)

	tel, err := telemetry.Setup(ctx, logger)
	if err != nil {
		return nil, fmt.Errorf("setup telemetry: %w", err)
	}

	// cleanups освобождает уже созданное, если сборка дальше не удалась.
	var cleanups []func()
	defer func() {
		if err == nil {
			return
		}
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}()
	cleanups = append(cleanups, func() { _ = tel.Shutdown(context.WithoutCancel(ctx)) })

	pool, err := postgres.NewPool(ctx, postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	})
	if err != nil {
		return nil, err
	}
	cleanups = append(cleanups, pool.Close)

	producer, err := kafka.NewProducer(cfg.BrokerBrokers, cfg.BrokerPublishTimeout)
	if err != nil {
		return nil, err
	}
	cleanups = append(cleanups, func() { producer.Close(context.WithoutCancel(ctx)) })

	pushClient, err := newPushGateway(cfg)
	if err != nil {
		return nil, err
	}
	cleanups = append(cleanups, pushClient.Close)

	txManager := transaction.NewManager(pool)
	repo := triprepo.New(pool)
	events := tripevents.New(producer, tel.Metrics, cfg.TripEventsTopic)

	hub, err := streams.New(cfg.PositionStreamBufferSize)
	if err != nil {
		return nil, err
	}

	stale := positions.New(positions.Config{
		CheckInterval:  cfg.PositionCheckInterval,
		StaleAfter:     cfg.PositionStaleAfter,
		Workers:        cfg.PositionWorkers,
		QueueSize:      cfg.PositionQueueSize,
		BatchSize:      cfg.PositionScanBatchSize,
		RequestTimeout: cfg.PushRequestTimeout,
		QueryTimeout:   cfg.DatabaseQueryTimeout,
	}, positions.Deps{
		Repo:    repo,
		Gateway: pushClient,
		Metrics: tel.Metrics,
		Log:     logger,
	})
	if err = tel.Metrics.RegisterPositionGauges(stale.QueueSize, stale.ActiveWorkers); err != nil {
		return nil, err
	}

	uc := usecases{
		create:        createuc.New(repo, txManager, tel.Metrics, logger, now),
		get:           getuc.New(repo),
		finish:        finishuc.New(repo, txManager, tel.Metrics, events, hub, logger, now),
		savePosition:  saveuc.New(repo, txManager, tel.Metrics, stale, hub, now),
		listPositions: listuc.New(repo, repo),
		watch:         watchuc.New(repo, hub),
	}

	httpHandler, err := newHTTPHandler(uc, pool, cfg.DatabaseQueryTimeout, logger)
	if err != nil {
		return nil, err
	}

	grpcSrv, err := newGRPCServer(uc, cfg.DatabaseQueryTimeout, logger)
	if err != nil {
		return nil, err
	}

	// Порт gRPC занимаем при сборке: если он занят, сервис не стартует, а уже
	// созданное закроется через cleanups.
	grpcLis, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		return nil, fmt.Errorf("listen grpc on %s: %w", cfg.GRPCAddr, err)
	}
	cleanups = append(cleanups, func() { _ = grpcLis.Close() })

	commands := tripcommands.New(uc.create, producer, tel.Metrics, logger,
		cfg.TripCommandsDLQTopic, cfg.DatabaseQueryTimeout, now)
	consumer, err := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:     cfg.BrokerBrokers,
		Group:       cfg.ConsumerGroup,
		Topic:       cfg.TripCommandsTopic,
		Concurrency: cfg.ConsumerConcurrency,
	}, commands, logger)
	if err != nil {
		return nil, err
	}

	return &Container{
		cfg:       cfg,
		logger:    logger,
		telemetry: tel,
		pool:      pool,
		push:      pushClient,
		positions: stale,
		streams:   hub,
		producer:  producer,
		consumer:  consumer,
		grpc:      grpcSrv,
		grpcLis:   grpcLis,
		server: &http.Server{
			Addr:              cfg.HTTPAddr,
			Handler:           httpHandler,
			ReadTimeout:       cfg.HTTPReadTimeout,
			ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
			WriteTimeout:      cfg.HTTPWriteTimeout,
			IdleTimeout:       cfg.HTTPIdleTimeout,
		},
	}, nil
}

// newPushGateway выбирает реализацию гейтвея по PUSH_TRANSPORT. По умолчанию
// gRPC; HTTP-реализация из работы 3 оставлена для отката.
func newPushGateway(cfg config.Config) (pushGateway, error) {
	if cfg.PushTransport == config.PushTransportHTTP {
		return push.New(cfg.PushHTTPURL, cfg.PushRequestTimeout), nil
	}

	return pushgrpc.New(cfg.PushGRPCAddr, cfg.PushRequestTimeout)
}

func newHTTPHandler(uc usecases, pool *pgxpool.Pool, timeout time.Duration, logger *slog.Logger) (http.Handler, error) {
	return router.New(router.Handlers{
		CreateTrip:    createhttp.New(uc.create, timeout, logger).Handle,
		GetTrip:       gethttp.New(uc.get, timeout, logger).Handle,
		FinishTrip:    finishhttp.New(uc.finish, timeout, logger).Handle,
		SavePosition:  savehttp.New(uc.savePosition, timeout, logger).Handle,
		ListPositions: listhttp.New(uc.listPositions, timeout, logger).Handle,
		Health:        health.New().Handle,
		Ready:         ready.New(pool, timeout, logger).Handle,
	}, logger)
}

func newGRPCServer(uc usecases, timeout time.Duration, logger *slog.Logger) (*grpc.Server, error) {
	watch := watchpositionsgrpc.New(uc.watch, timeout, logger)

	return grpcserver.New(grpcserver.Handlers{
		CreateTrip:    creategrpc.New(uc.create, timeout, logger).Handle,
		GetTrip:       getgrpc.New(uc.get, timeout, logger).Handle,
		FinishTrip:    finishgrpc.New(uc.finish, timeout, logger).Handle,
		AddPosition:   addpositiongrpc.New(uc.savePosition, timeout, logger).Handle,
		ListPositions: listpositionsgrpc.New(uc.listPositions, timeout, logger).Handle,
		WatchTripPositions: func(req *tripv1.WatchTripPositionsRequest, s grpc.ServerStreamingServer[tripv1.Position]) error {
			return watch.Handle(req, s)
		},
	}, logger)
}

// Run запускает HTTP- и gRPC-серверы, consumer и фоновый опрос и работает, пока
// контекст не отменён (сигнал остановки) или один из серверов не упадёт. После
// этого останавливает всё в пределах SHUTDOWN_TIMEOUT.
func (c *Container) Run(ctx context.Context) error {
	// Фоновые компоненты живут отдельным контекстом приложения, а не контекстом
	// сигнала: их останавливает только shutdown, и строго после серверов.
	c.positions.Start(context.WithoutCancel(ctx))
	c.consumer.Start()

	serverErr := make(chan error, 2)
	go func() {
		c.logger.Info("http server starting", "addr", c.cfg.HTTPAddr)

		if err := c.server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("http server: %w", err)
		}
	}()
	go func() {
		c.logger.Info("grpc server starting", "addr", c.cfg.GRPCAddr)

		if err := c.grpc.Serve(c.grpcLis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			serverErr <- fmt.Errorf("grpc server: %w", err)
		}
	}()

	var runErr error
	select {
	case runErr = <-serverErr:
	case <-ctx.Done():
		c.logger.Info("shutdown signal received")
	}

	return errors.Join(runErr, c.shutdown(ctx))
}

// shutdown останавливает сервис в фиксированном порядке:
//  0. закрываются потоки WatchTripPositions (hub);
//  1. HTTP- и gRPC-серверы перестают принимать запросы и дожидаются текущих;
//  2. consumer дорабатывает текущее сообщение и коммитит оффсеты;
//  3. сканер, затем воркеры (очередь дорабатывается);
//  4. продюсер отправляет буфер, закрываются клиенты, пул БД, сбрасывается телеметрия.
//
// Весь останов укладывается в SHUTDOWN_TIMEOUT, по его истечении выходим принудительно.
func (c *Container) shutdown(ctx context.Context) error {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.cfg.ShutdownTimeout)
	defer cancel()

	var (
		errs   []error
		errsMu sync.Mutex
		wg     sync.WaitGroup
	)
	addErr := func(err error) {
		errsMu.Lock()
		defer errsMu.Unlock()
		errs = append(errs, err)
	}

	// 0. Потоки WatchTripPositions сами не заканчиваются, и GracefulStop ждал бы
	// их до таймаута. Закрываем hub: каждый поток завершается с UNAVAILABLE
	// (клиент переподключится к другому экземпляру), новые подписки отклоняются.
	c.streams.Close()

	// 1. Пока идут запросы, они могут завершать поездки (публикуя события) и
	// сохранять координаты, поэтому продюсер, очередь и воркеры должны жить,
	// пока серверы не остановлены. Серверы останавливаются параллельно.
	wg.Go(func() {
		if err := c.server.Shutdown(shutdownCtx); err != nil {
			c.logger.Error("graceful shutdown failed, closing http server forcibly", "error", err)
			_ = c.server.Close()
			addErr(fmt.Errorf("shutdown http server: %w", err))
		}
	})
	wg.Go(func() {
		if err := stopGRPC(shutdownCtx, c.grpc); err != nil {
			c.logger.Error("graceful stop failed, grpc server stopped forcibly", "error", err)
			addErr(err)
		}
	})
	wg.Wait()

	// 2. Consumer создаёт поездки и пишет в DLQ: останавливается раньше бд и продюсера.
	if err := c.consumer.Stop(shutdownCtx); err != nil {
		c.logger.Error("consumer stopped with an error", "error", err)
		errs = append(errs, err)
	}

	// 3. Сканер останавливается (новых задач нет), воркеры дорабатывают очередь.
	if err := c.positions.Stop(shutdownCtx); err != nil {
		c.logger.Error("position workers stopped with an error", "error", err)
		errs = append(errs, err)
	}

	return errors.Join(append(errs, c.closeResources(shutdownCtx))...)
}

// stopGRPC вызывает GracefulStop (дожидается текущих вызовов), а если время
// вышло, обрывает соединения через Stop.
func stopGRPC(ctx context.Context, srv *grpc.Server) error {
	stopped := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(stopped)
	}()

	select {
	case <-stopped:
		return nil
	case <-ctx.Done():
		srv.Stop()
		<-stopped

		return fmt.Errorf("stop grpc server: %w", ctx.Err())
	}
}

// closeResources закрывает продюсера, клиенты, пул БД и телеметрию.
func (c *Container) closeResources(ctx context.Context) error {
	c.producer.Close(ctx)
	c.push.Close()

	poolClosed := make(chan struct{})
	go func() {
		c.pool.Close()
		close(poolClosed)
	}()

	select {
	case <-poolClosed:
		c.logger.Info("database pool closed")
	case <-ctx.Done():
		c.logger.Error("shutdown timeout exceeded, exiting forcibly")
		return errors.New("shutdown timeout exceeded")
	}

	if err := c.telemetry.Shutdown(ctx); err != nil {
		c.logger.Warn("telemetry shutdown failed", "error", err)
	}

	c.logger.Info("service stopped")

	return nil
}
