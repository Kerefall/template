package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/Kerefall/template/internal/model"
)

const (
	// commitTimeout - сколько ждём подтверждения коммита оффсетов.
	commitTimeout = 5 * time.Second
	// failureBackoff - пауза перед следующим poll, если брокер недоступен или
	// сообщение не удалось ни обработать, ни отправить в DLQ.
	failureBackoff = time.Second
)

// Handler обрабатывает одно сообщение. nil - сообщение обработано (в том числе
// отправлено в DLQ), его оффсет можно коммитить. Ошибка - сообщение не
// обработано и должно прийти снова: оффсет не коммитится.
type Handler interface {
	Handle(ctx context.Context, msg model.Message) error
}

// ConsumerConfig - параметры consumer-группы.
type ConsumerConfig struct {
	Brokers []string
	Group   string
	Topic   string
	// Concurrency - сколько партиций обрабатывается одновременно.
	Concurrency int
}

// Consumer читает топик в составе consumer-группы.
//
// Гарантия - at-least-once: автокоммит выключен, оффсет коммитится только после
// того, как сообщение обработано. Партиции обрабатываются независимо (до
// Concurrency одновременно), внутри партиции - строго по порядку. Ребалансировка
// не начнётся посреди пачки (BlockRebalanceOnPoll): сначала дорабатываем и
// коммитим, затем отдаём партиции.
type Consumer struct {
	client      *kgo.Client
	handler     Handler
	log         *slog.Logger
	tracer      trace.Tracer
	concurrency int

	// rewind возвращает позицию чтения партиции на сообщение, которое не
	// удалось обработать: следующий poll прочитает его снова. В тестах подменяется.
	rewind func(topic string, partition, epoch int32, offset int64)
	commit func(ctx context.Context, records ...*kgo.Record) error

	lagMu sync.Mutex
	lag   map[int32]int64

	stop chan struct{}
	done chan struct{}
}

// NewConsumer создаёт клиента группы и регистрирует gauge tripgo.consumer.lag.
func NewConsumer(cfg ConsumerConfig, handler Handler, log *slog.Logger) (*Consumer, error) {
	c := &Consumer{
		handler:     handler,
		log:         log,
		tracer:      otel.Tracer(instrumentationName),
		concurrency: max(cfg.Concurrency, 1),
		lag:         make(map[int32]int64),
		stop:        make(chan struct{}),
		done:        make(chan struct{}),
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.ConsumerGroup(cfg.Group),
		kgo.ConsumeTopics(cfg.Topic),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
		// Новая группа читает топик с начала: команды, положенные до первого
		// запуска сервиса, не теряются.
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
		kgo.OnPartitionsRevoked(c.forgetPartitions),
		kgo.OnPartitionsLost(c.forgetPartitions),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}
	c.client = client
	c.rewind = func(topic string, partition, epoch int32, offset int64) {
		client.SetOffsets(map[string]map[int32]kgo.EpochOffset{
			topic: {partition: {Epoch: epoch, Offset: offset}},
		})
	}
	c.commit = client.CommitRecords

	_, err = otel.Meter(instrumentationName).Int64ObservableGauge(
		"tripgo.consumer.lag",
		metric.WithUnit("{message}"),
		metric.WithDescription("Messages in the topic not yet processed by the consumer group."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(c.Lag())
			return nil
		}),
	)
	if err != nil {
		client.Close()
		return nil, fmt.Errorf("create tripgo.consumer.lag gauge: %w", err)
	}

	return c, nil
}

// Lag - сколько сообщений в назначенных партициях ещё не обработано: по каждой
// партиции high watermark минус следующий оффсет к обработке.
func (c *Consumer) Lag() int64 {
	c.lagMu.Lock()
	defer c.lagMu.Unlock()

	var total int64
	for _, l := range c.lag {
		total += l
	}

	return total
}

// Start запускает цикл чтения в отдельной горутине.
func (c *Consumer) Start() {
	c.log.Info("trip commands consumer starting")

	go func() {
		defer close(c.done)
		c.run()
	}()
}

// Stop останавливает чтение: текущее сообщение дорабатывается, обработанные
// коммитятся, затем клиент покидает группу. Если ctx истёк раньше, обработка
// обрывается, а недоработанные сообщения придут снова после рестарта.
func (c *Consumer) Stop(ctx context.Context) error {
	close(c.stop)

	select {
	case <-c.done:
	case <-ctx.Done():
		c.client.Close()
		<-c.done

		return fmt.Errorf("trip commands consumer did not stop in time: %w", ctx.Err())
	}

	c.client.Close()
	c.log.Info("trip commands consumer stopped")

	return nil
}

func (c *Consumer) run() {
	// pollCtx отменяется по Stop: poll прерывается сразу. Обработка идёт со своим
	// контекстом, чтобы текущее сообщение доработалось.
	pollCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-c.stop
		cancel()
	}()

	for {
		fetches := c.client.PollFetches(pollCtx)
		if fetches.IsClientClosed() || pollCtx.Err() != nil {
			c.client.AllowRebalance()
			return
		}

		failed := false
		fetches.EachError(func(topic string, partition int32, err error) {
			failed = true
			// Брокер недоступен: клиент сам переподключится, мы лишь ждём.
			c.log.Warn("kafka fetch failed", "topic", topic, "partition", partition, "error", err)
		})

		if c.processFetches(fetches) {
			failed = true
		}
		c.client.AllowRebalance()

		if failed {
			select {
			case <-time.After(failureBackoff):
			case <-c.stop:
			}
		}
	}
}

// processFetches обрабатывает пачку: каждую партицию в своей горутине (не больше
// concurrency одновременно), затем коммитит последние обработанные оффсеты.
// Возвращает true, если какое-то сообщение не удалось обработать.
func (c *Consumer) processFetches(fetches kgo.Fetches) bool {
	var (
		wg     sync.WaitGroup
		mu     sync.Mutex
		done   []*kgo.Record
		failed bool
		sem    = make(chan struct{}, c.concurrency)
	)

	fetches.EachPartition(func(p kgo.FetchTopicPartition) {
		if len(p.Records) == 0 {
			return
		}

		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()

			last, ok := c.processPartition(p.Records)

			mu.Lock()
			defer mu.Unlock()
			if last != nil {
				done = append(done, last)
				c.setLag(p.Partition, p.HighWatermark-(last.Offset+1))
			}
			if !ok {
				failed = true
			}
		}()
	})
	wg.Wait()

	if len(done) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), commitTimeout)
		defer cancel()

		// Коммитим после обработки. Если коммит не прошёл, сообщения придут ещё
		// раз - это штатно, повтор отсекает идемпотентный обработчик.
		if err := c.commit(ctx, done...); err != nil {
			c.log.Error("kafka commit failed", "error", err)
		}
	}

	return failed
}

// processPartition обрабатывает сообщения одной партиции по порядку. Возвращает
// последнее обработанное сообщение (его оффсет и коммитится) и false, если
// обработка прервалась на ошибке. Прерванная партиция откатывается на
// необработанное сообщение. Остановка сервиса тоже прерывает цикл, но только
// между сообщениями.
func (c *Consumer) processPartition(records []*kgo.Record) (*kgo.Record, bool) {
	var last *kgo.Record

	for _, r := range records {
		select {
		case <-c.stop:
			c.rewind(r.Topic, r.Partition, r.LeaderEpoch, r.Offset)
			return last, true
		default:
		}

		if err := c.handle(r); err != nil {
			c.log.Error("message was not processed, it will be read again",
				"topic", r.Topic, "partition", r.Partition, "offset", r.Offset, "error", err)
			c.rewind(r.Topic, r.Partition, r.LeaderEpoch, r.Offset)

			return last, false
		}
		last = r
	}

	return last, true
}

// handle продолжает трейс из заголовков сообщения и вызывает обработчик.
func (c *Consumer) handle(r *kgo.Record) error {
	ctx := otel.GetTextMapPropagator().Extract(context.Background(), headerCarrier{record: r})
	ctx, span := c.tracer.Start(ctx, "process "+r.Topic,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.operation.type", "process"),
			attribute.String("messaging.destination.name", r.Topic),
			attribute.Int("messaging.destination.partition.id", int(r.Partition)),
			attribute.Int64("messaging.kafka.offset", r.Offset),
		),
	)
	defer span.End()

	err := c.handler.Handle(ctx, fromRecord(r))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, "message was not processed")
	}

	return err
}

func (c *Consumer) setLag(partition int32, lag int64) {
	c.lagMu.Lock()
	defer c.lagMu.Unlock()

	c.lag[partition] = max(lag, 0)
}

// forgetPartitions убирает отданные партиции из подсчёта лага: их теперь
// читает другой экземпляр.
func (c *Consumer) forgetPartitions(_ context.Context, _ *kgo.Client, revoked map[string][]int32) {
	c.lagMu.Lock()
	defer c.lagMu.Unlock()

	for _, partitions := range revoked {
		for _, p := range partitions {
			delete(c.lag, p)
		}
	}
}
