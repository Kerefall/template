## Лабораторная работа 4. gRPC и события

Сервис отдаёт те же операции двумя транспортами (HTTP и gRPC) над одними
usecase, ходит в Push Service по gRPC, публикует `TripCompletedEvent` при
завершении поездки и создаёт поездки по `CreateTripCommand` из брокера —
идемпотентно, с DLQ для того, что обработать не удалось. Подробности — в
README (разделы «gRPC», «Push Service по gRPC», «События и команды»).

### Что сделано

- **proto-контракт** `contracts/proto/trip/v1/trip_service.proto`: пять методов,
  `Timestamp`, enum статуса с `UNSPECIFIED = 0`, деньги `int64`; фильтры
  `from/to/limit` из заготовки убраны в `reserved` (HTTP их не поддерживает).
  Генерация — `make generate` (`go tool buf generate`, внешний `protoc` не нужен),
  сгенерированный код закоммичен, повторная генерация диффа не даёт.
- **gRPC-сервер** на `GRPC_ADDR`: методы в `internal/grpc/trip/<метод>/`,
  маппинг ошибок в одном месте (`internal/grpc/grpcerror`), конвертация
  proto ↔ домен в `internal/grpc/convert`; interceptor'ы recover, логирование,
  трассировка, метрики (`rpc.server.duration`); `grpc_health_v1` и reflection;
  `GracefulStop` в общем shutdown.
- **Push Service по gRPC** (`internal/gateway/pushgrpc`): соединение одно на
  сервис, таймаут `PUSH_REQUEST_TIMEOUT` на вызов, `UNAVAILABLE` /
  `DEADLINE_EXCEEDED` / `RESOURCE_EXHAUSTED` различаются в логах и в
  `rpc.client.duration`. HTTP-реализация оставлена, выбор — `PUSH_TRANSPORT`.
- **Producer** (`internal/producer/tripevents`): `trip.events.v1`, ключ
  `trip_id`, заголовки `event_type`, `event_id`, `content-type`; ошибка
  публикации — `Error` в лог и `tripgo.events.published{result="error"}`, клиент
  всё равно получает `200`.
- **Consumer** (`internal/consumer/tripcommands` + `internal/infra/kafka`):
  группа `trip-service`, ручной коммит после обработки, партиции параллельно,
  внутри партиции по порядку; идемпотентность — `processed_commands` в одной
  транзакции с созданием поездки (миграция `20261207120000`).
- **DLQ** `trip.commands.v1.dlq`: сообщение как есть + `dlq.reason`,
  `dlq.error`, `dlq.original_topic`, `dlq.original_partition`,
  `dlq.original_offset`, `dlq.occurred_at`; оффсет коммитится.
- **Метрики**: `rpc.server.duration`, `rpc.client.duration`,
  `messaging.publish.duration`, `tripgo.events.published`,
  `tripgo.commands.consumed`, `tripgo.consumer.lag`.
- **Со звёздочкой: `WatchTripPositions`** (server streaming): hub подписчиков
  (`internal/stream/positions`) с отдельным буфером на клиента
  (`POSITION_STREAM_BUFFER_SIZE`); медленного клиента отключаем с
  `RESOURCE_EXHAUSTED`, поток закрывается с `OK` при finish, при отключении
  клиента (плюс keepalive) и с `UNAVAILABLE` при остановке сервиса — до
  `GracefulStop`, чтобы тот не ждал вечных потоков. Своих горутин хендлер не
  создаёт; тесты hub и потока через `bufconn` идут под `goleak`.
- **Со звёздочкой: сквозная трассировка**: W3C TraceContext через
  gRPC-метаданные и заголовки Kafka; `make send-command` (`cmd/sendcommand`)
  отправляет команду с `traceparent` и печатает `trace_id` — в Jaeger один трейс
  `send-command → publish → process → запросы в бд` на два сервиса.
- **Строгий RFC 3339**: `recorded_at` и `issued_at` с невалидным смещением
  (`+03:60`, `+24:00`) отклоняются — `400` / DLQ (`internal/timeformat`).

### Дифф в `internal/usecase`

Из-за перевода push-гейтвея на gRPC диффа в `internal/usecase` и
`internal/worker` **нет**: интерфейс `pushGateway` воркера не менялся, тесты
воркеров не правились.

Изменения в usecase (не из-за пушей):

- `trip/create` — добавлен `CreateFromCommand` для consumer'а: тот же путь
  создания поездки, плюс запись `command_id` в `processed_commands` в той же
  транзакции. Логика создания не продублирована (общий `create`).
- `trip/finish` — после коммита публикуется `TripCompletedEvent` через новый
  интерфейс `eventPublisher`; в тесты добавлен мок и сценарий «ошибка
  публикации не ломает завершение». Для стриминга там же после коммита
  вызывается `CloseTrip` (интерфейс `tripStreams`) — потоки поездки
  закрываются с `OK`.
- `position/save` — после коммита точка отдаётся подписчикам через интерфейс
  `positionStream.Publish` (неблокирующий, запрос не ждёт клиентов); в тест
  успешного сохранения добавлено ожидание этого вызова.
- `position/watch` — новый usecase для `WatchTripPositions`: подписка, затем
  проверка, что поездка существует и активна.

### Где может потеряться событие

Событие публикуется после `COMMIT`, отдельно от транзакции: если брокер
недоступен, процесс упал сразу после коммита или shutdown оборвал публикацию,
поездка завершена, а события нет. Закрывается outbox в работе 5. Подробно — в
README.

### Скриншот DLQ-сообщения из Redpanda Console

Битая команда (нет `driver_id`) в `trip.commands.v1.dlq`, вкладка Headers:

![DLQ-сообщение с заголовками dlq.*](docs/dlq-screenshot.png)

### Как проверить

```bash
make generate && make lint && make test
tripgoctl environment start && make migrate && make run
grpcurl -plaintext localhost:9091 list
```

Сценарии с брокером (валидная команда, повтор, битая → DLQ) — в README,
раздел «Как проверить брокер»:

```bash
make send-command                    # печатает trace_id - искать в Jaeger
make send-command ARGS="-repeat 2"   # дубль - одна поездка
make send-command ARGS="-invalid"    # в DLQ
grpcurl -plaintext -d '{"trip_id":"'$TRIP_ID'"}' localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
```
