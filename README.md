# TripGo — Trip Service

Сервис поездок для такси (MVP). Лабораторная работа 1: HTTP API и PostgreSQL. Лабораторная работа 2: слои, тесты, линтер и observability. Лабораторная работа 3: координаты, маршрут и опрос устаревших поездок. Лабораторная работа 4: второй транспорт (gRPC), Push Service по gRPC, события и команды через брокер (Redpanda/Kafka), DLQ.

Сервис создаёт поездку, отдаёт её и завершает. Данные лежат в PostgreSQL, схема
накатывается миграциями, создание и завершение поездки пишут в две таблицы в
одной транзакции.

## Требования

- Go 1.26+
- [`tripgoctl`](https://github.com/course-go-autumn-2026/course-infra) — поднимает PostgreSQL
- `golangci-lint` — только для `make lint`

`oapi-codegen`, `goose`, `mockgen`, `buf`, `protoc-gen-go` и `protoc-gen-go-grpc`
отдельно ставить не нужно: они подключены в `go.mod` как инструменты
(`go tool ...`). Внешний `protoc` тоже не нужен — код из proto генерирует `buf`.

## Быстрый старт

```bash
tripgoctl cluster start          # один раз на машине
tripgoctl environment start      # PostgreSQL, observability, Push Service, Redpanda; создаёт .env
tripgoctl connect                # ссылка на Redpanda Console и готовые команды rpk
make migrate                     # накатить миграции
make run                         # запустить сервис: HTTP :8080, gRPC :9091
```

Адреса берутся из `.env`, который создаёт `tripgoctl`. Файлы `.env` и `.tripgo/`
в git не попадают. Список переменных с безопасными значениями по умолчанию лежит
в `.env.example`.

## Переменные окружения

| Переменная | Обязательная | Что задаёт |
|---|---|---|
| `HTTP_ADDR` | да | адрес HTTP-сервера, например `:8080` |
| `LOG_LEVEL` | да | уровень логов: `debug`, `info`, `warn`, `error` |
| `SHUTDOWN_TIMEOUT` | да | общий бюджет на остановку, например `10s` |
| `DATABASE_URL` | да | строка подключения к PostgreSQL |
| `DATABASE_MAX_CONNS` | да | максимум соединений в пуле |
| `DATABASE_MIN_CONNS` | да | минимум соединений в пуле |
| `DATABASE_MAX_CONN_LIFETIME` | да | время жизни соединения, например `30m` |
| `DATABASE_CONNECT_TIMEOUT` | да | таймаут подключения к бд (и первого `Ping`) |
| `DATABASE_QUERY_TIMEOUT` | да | таймаут операции с бд в одном запросе |
| `HTTP_READ_TIMEOUT` | нет, `10s` | `ReadTimeout` сервера |
| `HTTP_READ_HEADER_TIMEOUT` | нет, `5s` | `ReadHeaderTimeout` сервера |
| `HTTP_WRITE_TIMEOUT` | нет, `10s` | `WriteTimeout` сервера |
| `HTTP_IDLE_TIMEOUT` | нет, `60s` | `IdleTimeout` сервера |
| `PUSH_TRANSPORT` | нет, `grpc` | транспорт до Push Service: `grpc` или `http` |
| `PUSH_GRPC_ADDR` | да, при `grpc` | адрес Push Service по gRPC (tripgoctl кладёт его в `.env`) |
| `PUSH_HTTP_URL` | да, при `http` | адрес Push Service по HTTP (tripgoctl кладёт его в `.env`) |
| `PUSH_REQUEST_TIMEOUT` | нет, `1s` | таймаут одного запроса в Push Service |
| `GRPC_ADDR` | нет, `:9091` | адрес gRPC-сервера |
| `BROKER_BROKERS` | да | адреса брокера через запятую (tripgoctl кладёт их в `.env`) |
| `BROKER_PUBLISH_TIMEOUT` | нет, `2s` | сколько ждём подтверждения публикации |
| `TRIP_EVENTS_TOPIC` | нет, `trip.events.v1` | топик событий |
| `TRIP_COMMANDS_TOPIC` | нет, `trip.commands.v1` | топик команд |
| `TRIP_COMMANDS_DLQ_TOPIC` | нет, `trip.commands.v1.dlq` | DLQ команд |
| `CONSUMER_GROUP` | нет, `trip-service` | consumer-группа |
| `CONSUMER_CONCURRENCY` | нет, `4` | сколько партиций обрабатывается одновременно |
| `POSITION_CHECK_INTERVAL` | нет, `30s` | период тикера сканера; он же пауза между повторными пушами |
| `POSITION_STALE_AFTER` | нет, `60s` | сколько без координат, чтобы поездка считалась устаревшей |
| `POSITION_WORKERS` | нет, `4` | число воркеров |
| `POSITION_QUEUE_SIZE` | нет, `100` | ёмкость очереди |
| `POSITION_SCAN_BATCH_SIZE` | нет, `100` | размер порции при чтении выборки из бд |
| `POSITION_STREAM_BUFFER_SIZE` | нет, `64` | буфер координат на одного подписчика `WatchTripPositions`; переполнился - клиента отключают |

Телеметрия настраивается стандартными переменными OpenTelemetry (значения по
умолчанию лежат в `.env.example`, адрес коллектора приходит в `.env`):

| Переменная | Что задаёт |
|---|---|
| `OTEL_SERVICE_NAME` | имя сервиса, `trip-service` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | адрес коллектора |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | протокол: `http/protobuf` или `grpc` |
| `OTEL_RESOURCE_ATTRIBUTES` | атрибуты ресурса (`service.namespace`, `deployment.environment`) |
| `OTEL_TRACES_SAMPLER` | сэмплирование трейсов, например `parentbased_always_on` |

Если коллектор недоступен, сервис работает штатно: ошибки экспорта пишутся в лог
уровнем `warn`.

Если обязательная переменная не задана или значение некорректно, сервис не
стартует и завершается с кодом 1 и понятным сообщением. Таймауты HTTP сделаны
необязательными, потому что `tripgoctl` кладёт в `.env` только переменные базы и
сервера.

## Команды

| Команда | Что делает |
|---|---|
| `make generate` | OpenAPI-код (`api/oapi-codegen.yaml`), protobuf/gRPC-код (`go tool buf generate`, конфиг `buf.yaml` и `buf.gen.yaml`) и моки (`go generate ./...`) |
| `make migrate` | накатывает миграции (`goose up`) |
| `make migrate-down` | откатывает одну последнюю миграцию (`goose down`) |
| `make run` | запускает сервис локально |
| `make test` | `go test -race` по всему проекту, включая интеграционные тесты на PostgreSQL; в конце печатает покрытие `usecase` и `domain` |
| `make test-integration` | только интеграционные тесты на реальных PostgreSQL и брокере |
| `make lint` | `golangci-lint run ./...` |
| `make fmt` | `golangci-lint fmt` (gofumpt и gci) |
| `make check-layers` | проверяет, что `internal/domain` не импортирует инфраструктуру |

Сгенерированный код (`internal/generated/api.gen.go`, `internal/generated/{trip,push}/v1/*.pb.go`)
и моки (`mocks_test.go`) коммитятся, руками не правятся. `contracts/proto/trip/v1/trip_service.proto` —
наш контракт, `contracts/proto/push/v1/push.proto` — опубликованный контракт соседа,
скопирован без правок (его `go_package` переопределён в `buf.gen.yaml`).

## Архитектура

```
cmd/service/main.go          читает конфиг, собирает контейнер, запускает, ждёт сигнала
internal/
  config/                    разбор и валидация переменных окружения
  container/                 создаёт все зависимости и связывает их между собой
  domain/trip/               поездка: статусы, переход active -> completed, правила, ошибки домена
  model/                     структуры, которые ходят между слоями
  usecase/trip/{create,get,finish}/   сценарии: usecase.go, contract.go, тесты, моки
  http/
    trip/{create,get,finish}/         ручки: handler.go, contract.go, convert.go, тесты, моки
    health/, ready/                   liveness и readiness
    domainerror/             единственное место, где ошибка превращается в Problem
    middleware/              Recover -> Tracing -> Logging -> Metrics
    router/                  связывает сгенерированный интерфейс с хендлерами
    respond/                 запись JSON-ответа
  usecase/position/{save,list}/       сохранить координату, получить маршрут
  http/position/{save,list}/          ручки координат и маршрута
  grpc/
    trip/{create,get,finish,addposition,listpositions}/   методы TripService: handler.go, contract.go, тесты, моки
    convert/                 proto <-> домен (единственное место, где видны сгенерированные типы)
    grpcerror/               единственное место, где ошибка превращается в код gRPC
    interceptor/             Tracing -> Logging -> Metrics -> Recover
    server/                  сервер: TripService, grpc_health_v1, reflection
  consumer/tripcommands/     обработчик CreateTripCommand: разбор, usecase, DLQ
  producer/tripevents/       TripCompletedEvent: тело, ключ, заголовки, метрика
  worker/positions/          опрос устаревших поездок: сканер, очередь, воркеры
  gateway/push/              HTTP-клиент Push Service (работа 3, PUSH_TRANSPORT=http)
  gateway/pushgrpc/          gRPC-клиент Push Service (по умолчанию)
  infra/kafka/               клиент брокера (franz-go): продюсер и consumer-группа
  repository/trip/           хранение поездок и координат в PostgreSQL (pgx + squirrel)
  infra/postgres/            пул pgx, трейсинг запросов
  infra/postgres/transaction/  менеджер транзакций
  infra/telemetry/           OpenTelemetry и slog
  generated/                 код, сгенерированный из OpenAPI и protobuf
contracts/proto/             proto-контракты (trip — наш, push — соседа)
migrations/                  SQL-миграции goose
```

**Кто от кого зависит.** Зависимости направлены внутрь: транспорт и репозитории
знают про usecase, usecase знает про домен, домен не знает ни про кого. Это
проверяет `depguard` в `.golangci.yml`: `domain` не импортирует `net/http`,
`chi`, `pgx`, `squirrel`, `otel` и сгенерированный код, `usecase` не импортирует
`net/http`, `chi`, `pgx`, `squirrel` и сгенерированный код, `http/*` не
импортирует `repository/*` и `infra/*`. Пакет на действие: у каждого
usecase и каждой ручки свой пакет с одним именем на всех слоях.

**Где объявлены интерфейсы и почему.** Интерфейсы лежат в `contract.go` пакета,
который их использует, и неэкспортируемые: `tripRepository`, `txManager` и
`metrics` у usecase, `usecase` у хендлеров, `pinger` у `ready`. Потребитель сам
формулирует, что ему нужно, поэтому интерфейсы узкие (у `get` один метод) и их
легко мокать. Реализаций может быть несколько, а репозиторий и менеджер
транзакций про эти интерфейсы не знают. Так и подключён второй транспорт в
работе 4: `internal/grpc/trip/*` и `internal/consumer/tripcommands` вызывают те
же usecase, что и HTTP-ручки, и собираются в `container`.

**Сборка.** Все зависимости создаются в `internal/container`, вручную, без
DI-фреймворка. Только там встречаются `postgres.NewPool` и конструкторы
репозиториев; `main.go` ничего не создаёт сам.

**Ошибки.** Доменные ошибки (`ErrTripNotFound`, `ErrTripCompleted`,
`ErrDriverBusy`, `ValidationError`) объявлены в `internal/domain/trip`.
`domainerror.Problem` — единственный `switch` по `errors.Is`/`errors.As`,
который превращает ошибку в `Problem` (RFC 9457); хендлер передаёт ему ошибку
usecase и не разбирает её сам. Всё незнакомое уходит клиенту как `500` без
подробностей, подробности пишутся в лог и в спан.

**Отступления от раскладки курса.** Пакеты `health` и `ready` лежат в `http/`
рядом с ручками поездок, а общий помощник записи JSON вынесен в
`http/respond`. `.golangci.yml` написан по требованиям работы, потому что
исходного `config/golangci.yml` курса в репозитории нет.

## Тесты

- `make test` запускает всё с `-race`, в том числе интеграционные тесты с тегом
  `integration` (нужны `tripgoctl environment start` и `make migrate`), и печатает
  покрытие `internal/usecase/...` и `internal/domain/...` (должно быть не ниже 50%).
  Тесты не зависят от порядка.
- Доменные правила (`New`, `Finish`) проверяют обычные table-driven тесты без
  моков, usecase — gomock (`MocktripRepository`, `MocktxManager`, `Mockmetrics`),
  хендлеры — `httptest` плюс мок usecase, маппинг ошибок — table-driven тест на
  `domainerror.Problem`.
- Интеграционные тесты (тег `integration`, отдельно — `make test-integration`) работают с базой из `tripgoctl
  environment start`, адрес берётся из `DATABASE_URL`, миграции должны быть
  накатаны. Каждый тест создаёт нового водителя, убирает за собой свои данные и
  проходит при повторном запуске. Один из тестов проверяет, что при ошибке второй
  вставки откатывается и первая.
- Моки генерирует `mockgen` по `//go:generate` (`go tool mockgen`) в
  `mocks_test.go` рядом с кодом: `make generate`.
- Работа 4: каждый gRPC-метод — успех и все коды из таблицы маппинга
  (`internal/grpc/trip/*`); сервер целиком через `bufconn` — health, reflection,
  recover (`internal/grpc/server`); конвертация proto ↔ домен в обе стороны с
  `nil` и нулевым временем (`internal/grpc/convert`); gRPC-гейтвей пушей против
  фейкового сервера: поля команды, переиспользование соединения, классификация
  кодов, таймаут (`internal/gateway/pushgrpc`); producer — ключ, заголовки и тело
  (`internal/producer/tripevents`); consumer — валидная команда, повтор, битое
  сообщение в DLQ с заголовками и следующая за ним валидная
  (`internal/consumer/tripcommands`); цикл консьюмера — порядок внутри партиции,
  независимость партиций, откат и коммит (`internal/infra/kafka`). Тесты usecase
  и воркеров из работы 3 после перевода пушей на gRPC не менялись.
- `WatchTripPositions` (под `goleak`): hub — доставка всем подписчикам поездки,
  изоляция поездок, переполнение буфера, `CloseTrip`, `Close`, повторный
  `Unsubscribe`, конкурентные `Publish`/`Unsubscribe` (`internal/stream/positions`);
  поток целиком через `bufconn` с настоящим сервером и interceptor'ами — два
  подписчика получают точки, `finish` закрывает поток с `OK`, отключение
  клиента снимает подписку, остановка даёт `UNAVAILABLE`, ошибки usecase
  `NOT_FOUND` / `FAILED_PRECONDITION` / `INTERNAL`, невалидный id; медленный
  клиент с зависшим `Send` получает `RESOURCE_EXHAUSTED`, остальные подписчики
  продолжают получать точки (`internal/grpc/trip/watchpositions`); usecase
  `watch` — подписка снимается, если поездки нет или она завершена.
- Интеграционные (тег `integration`): `processed_commands` на реальной бд и
  команда, отправленная в реальный топик (окружение `tripgoctl`, нужен
  `BROKER_BROKERS`), которая приводит к одной поездке в бд, даже если доставлена
  дважды (`internal/infra/kafka/integration_test.go`).

## Телеметрия

- **Логи.** `log/slog`, JSON, stdout, уровень из `LOG_LEVEL`. Логгер передаётся
  зависимостью, глобального `slog.Default()` в коде нет. Если запись сделана
  внутри спана, в неё добавляются `trace_id` и `span_id`. Middleware пишет одну
  запись `request handled` на запрос (`method`, `route`, `status`, `duration_ms`),
  `Info` для 2xx и 4xx и `Error` только для 5xx. Тела запроса и ответа не
  логируются. Создание и завершение поездки логируются отдельно, в usecase.
- **Трейсы.** Корневой спан на запрос с именем `POST /api/v1/trips` (метод и шаблон
  маршрута), каждый запрос в БД — отдельный спан от `otelpgx`, подключённого на
  уровне пула, с атрибутами `db.operation.name` и `db.collection.name`.
  5xx помечают спан `codes.Error` и `error.type`. Контекст W3C TraceContext
  продолжается из заголовков.
- **Метрики.** `http.server.request.duration`, `http.server.active_requests`,
  `db.client.operation.duration`, `tripgo.trips.created`, `tripgo.trips.completed`.
  Работа 4: `rpc.server.duration` и `rpc.client.duration` (`rpc.method`,
  `rpc.grpc.status_code`), `messaging.publish.duration`
  (`messaging.destination.name`), `tripgo.events.published` (`event_type`,
  `result` = `ok` | `error`), `tripgo.commands.consumed` (`result` = `ok` |
  `duplicate` | `dlq`), `tripgo.consumer.lag`.
  В `http.route` кладётся только шаблон маршрута: если подставлять туда
  конкретный `tripId`, на каждую поездку заведётся своя временная серия, и метрика
  перестанет агрегироваться.
- **Порядок middleware:** `Recover -> Tracing -> Logging -> Metrics -> роутер`.
  `Recover` ловит панику, логирует её со стектрейсом и отдаёт `500 internal_error`.

## Опрос устаревших поездок

Если по активной поездке давно не было координат, сервис сам просит устройство
водителя прислать её: отправляет команду `REQUEST_POSITION` в Push Service. Горутины
на поездку нет: на десятках тысяч поездок такая схема не живёт.

```
                  тик раз в POSITION_CHECK_INTERVAL
                               |
                               v
  PostgreSQL ---> [ сканер ]  читает порциями ---> [ очередь ] ---> [ воркеры x N ] ---> Push Service
  (один запрос,    1 горутина   по POSITION_       ёмкость            POSITION_WORKERS      HTTP, таймаут
   время в SQL)                 SCAN_BATCH_SIZE    POSITION_QUEUE_SIZE                      PUSH_REQUEST_TIMEOUT
                                                        ^
  POST /positions: пришла координата ---- Cancel -------+
```

**Выборка.** Один SQL: активные поездки, у которых с последней активности
(`last_position_at`, а если координат не было, `started_at`) прошло больше
`POSITION_STALE_AFTER`. Время считается в самом запросе. Сначала идут поездки,
которые молчат дольше всех. Читается порциями по `POSITION_SCAN_BATCH_SIZE`,
продолжение идёт по паре `(время активности, id)`, поэтому поездки с одинаковым
временем на границе порций не теряются и не читаются дважды. Под запрос создан
частичный индекс `trips_active_last_activity_idx` (отдельной миграцией, создаётся
`CONCURRENTLY`).

**Сканер.** Одна горутина с тикером. Обход выполняется в ней же, поэтому два обхода
параллельно не идут. Постановка в очередь не блокируется. Каждый результат
учитывается в `tripgo.stale_checks{result}`: `queued`, `duplicate` или `dropped`.
Каждый запрос выборки идёт с таймаутом `DATABASE_QUERY_TIMEOUT`: если строки
`trips` заблокированы, запрос обрывается, обход заканчивается с ошибкой в логе, а
следующий тик начинается как обычно. Сколько строк прочитано за тик (в том числе
`0` на пустом тике), записывается в гистограмму `tripgo.stale_checks.rows_read`:
из суммы `stale_checks` это число не вывести, потому что при вытеснении одна
строка даёт там два результата.

**Очередь.** Ограниченная, с приоритетом: воркер всегда берёт поездку, которая молчит
дольше всех, на каком бы тике она ни попала в очередь (`container/heap`, две кучи:
по давности для воркера и по свежести для вытеснения). Одна поездка не может быть в
очереди дважды: множество «сейчас в очереди» лежит под тем же мьютексом, что и сама
очередь, и хранит поездки до конца обработки воркером. Поэтому следующий тик не
поставит поездку заново, даже если Push Service отвечает дольше периода тикера.

**Что будет, когда очередь заполнена.** Постановка не блокируется. Если новая
поездка молчит дольше самой свежей в очереди, она занимает её место, а вытесненная
учитывается как `dropped`. Если новая свежее всех, дропается она сама. Каждая
дропнутая задача увеличивает оба счётчика: `tripgo.stale_checks{result="dropped"}`
и `tripgo.position_requests{result="dropped"}`. В обоих случаях пишется одна запись `Warn` на порцию, а обход прекращается: остальные
поездки всё равно не поместились бы. Поездка не теряется: она по-прежнему без
координат и попадёт в выборку на следующем тике.

**Отмена.** Когда приходит координата, сохраняющий её usecase вызывает `Cancel`:
задача убирается из очереди, а если воркер уже взял её, он перед отправкой видит
отметку и в Push Service не идёт (`tripgo.position_requests{result="dropped"}`).

**Воркеры.** `POSITION_WORKERS` штук, запускаются при старте и живут до остановки.
Ошибка Push Service (или паника в обработке) не убивает воркера. Вызов идёт с
таймаутом `PUSH_REQUEST_TIMEOUT`, одна попытка, без ретраев. В каждой команде
новый `request_id` (UUID), он обязателен по контракту Push Service и пишется в
атрибут спана `push.request_id`.

**Остановка.** Порядок виден в `container.shutdown`: HTTP-сервер перестаёт
принимать запросы и дожидается текущих, затем останавливается сканер, воркеры
дорабатывают очередь (в пределах `SHUTDOWN_TIMEOUT`), затем закрываются HTTP-клиент
Push Service и пул БД. Если время вышло, остаток очереди выбрасывается, запросы в
Push Service отменяются, сервис пишет об этом в лог и выходит с ошибкой. Горутин
после остановки не остаётся: это проверяет `goleak`.

**Сохранение координаты.** `INSERT` в `trip_positions` и обновление
`trips.last_position_at` выполняются в одной транзакции. Обновление делает сам
запрос: `last_position_at = GREATEST(last_position_at, $recorded_at)`, поэтому
опоздавшая старая координата не состарит поездку. Завершённая поездка координат не
принимает (`409 trip_completed`).

**Упрощения.** Отметку об отправленной команде не храним: если устройство не
ответило, поездка попадёт в выборку на следующем тике, то есть период тикера и есть
пауза между повторными пушами. Задания со звёздочкой сделаны: выборка читается
порциями, а очередь приоритетная.

## gRPC (лабораторная работа 4)

Сервер слушает `GRPC_ADDR` (`:9091`) рядом с HTTP. Оба транспорта вызывают одни
и те же usecase: валидация бизнес-правил, транзакции и репозитории не
дублируются. В gRPC-слое только разбор запроса (UUID, обязательные сообщения) и
конвертация proto ↔ домен (`internal/grpc/convert`); доменные структуры без
protobuf-тегов, сгенерированные типы дальше `internal/grpc` не уходят.

| Метод | Запрос → ответ | Коды |
|---|---|---|
| `CreateTrip` | `CreateTripRequest` → `Trip` | `OK`, `INVALID_ARGUMENT`, `ALREADY_EXISTS`, `INTERNAL` |
| `GetTrip` | `GetTripRequest` → `Trip` | `OK`, `INVALID_ARGUMENT`, `NOT_FOUND`, `INTERNAL` |
| `FinishTrip` | `FinishTripRequest` → `Trip` | `OK`, `INVALID_ARGUMENT`, `NOT_FOUND`, `FAILED_PRECONDITION`, `INTERNAL` |
| `AddPosition` | `AddPositionRequest` → `Position` | `OK`, `INVALID_ARGUMENT`, `NOT_FOUND`, `FAILED_PRECONDITION`, `INTERNAL` |
| `ListPositions` | `ListPositionsRequest` → `ListPositionsResponse` | `OK`, `INVALID_ARGUMENT`, `NOT_FOUND`, `INTERNAL` |
| `WatchTripPositions` | `WatchTripPositionsRequest` → `stream Position` | `OK` (поездка завершена), `INVALID_ARGUMENT`, `NOT_FOUND`, `FAILED_PRECONDITION`, `RESOURCE_EXHAUSTED` (медленный клиент), `UNAVAILABLE` (остановка сервиса), `INTERNAL` |

Плюс `grpc.health.v1.Health` и reflection (`grpcurl ... list` работает без proto-файла).

**Маппинг ошибок** собран в одном месте — `internal/grpc/grpcerror` (аналог
`domainerror` в HTTP):

| Доменная ошибка | gRPC | HTTP |
|---|---|---|
| валидация (`ValidationError`, не UUID, нет обязательного поля) | `INVALID_ARGUMENT` | `400` |
| `ErrTripNotFound` | `NOT_FOUND` | `404` |
| `ErrTripCompleted` | `FAILED_PRECONDITION` | `409` |
| `ErrDriverBusy` | `ALREADY_EXISTS` | `409` |
| прочее | `INTERNAL` (подробности только в логе и спане) | `500` |

**Контракт.** Временные метки — `google.protobuf.Timestamp`; незаполненные
`finished_at` и `last_position_at` в ответе не передаются (а не приходят как
1970-01-01). `status` — enum с `TRIP_STATUS_UNSPECIFIED = 0`, деньги — `int64`.
Поля `from`, `to`, `limit` из заготовки `ListPositionsRequest` убраны в
`reserved`: HTTP-ручка маршрута фильтров не поддерживает, а транспорты должны
отдавать одно и то же.

**Interceptor'ы:** `Tracing -> Logging -> Metrics -> Recover -> хендлер`.
Трейс продолжается из метаданных (W3C TraceContext), спан называется полным
именем метода. Логирование — одна запись `rpc handled` на вызов, `Error` только
для серверных кодов. Метрика `rpc.server.duration{rpc.method, rpc.grpc.status_code}`.
`Recover` стоит ближе всех к хендлеру, поэтому после паники спан, лог и метрика
видят настоящий код `INTERNAL`.

**Остановка.** `GracefulStop` в общем shutdown параллельно с `http.Server.Shutdown`;
если `SHUTDOWN_TIMEOUT` вышел, соединения обрываются через `Stop`. Перед этим
закрываются потоки `WatchTripPositions` (см. ниже), иначе `GracefulStop` ждал
бы их до таймаута.

### `WatchTripPositions` (server streaming)

Клиент подписывается на поездку и получает каждую новую координату, сохранённую
через HTTP или `AddPosition`, пока поездка активна.

- **Подписчики.** `internal/stream/positions.Hub` в памяти процесса: у каждого
  подписчика свой буфер на `POSITION_STREAM_BUFFER_SIZE` точек (по умолчанию 64),
  на одну поездку может смотреть сколько угодно клиентов. `save` после коммита
  вызывает `Publish`: отправка неблокирующая, медленный подписчик не тормозит ни
  запрос, ни других подписчиков.
- **Медленный клиент.** Буфер переполнился — подписка снимается, поток
  закрывается с `RESOURCE_EXHAUSTED`, в лог `Warn`, метрика
  `tripgo.position_streams.slow_clients`. Точки, оставшиеся в буфере, не
  досылаются. Память на клиента ограничена: буфер hub плюс окно flow control
  HTTP/2.
- **Закрытие.** Поездку завершили (`finish` вызывает `CloseTrip` после
  коммита) — поток закрывается с `OK`, клиент получает `io.EOF`. Клиент
  отключился или отменил вызов — хендлер выходит по контексту, подписка
  снимается в `defer`. Пропавших без FIN клиентов находит keepalive сервера
  (ping каждые 30 с, 10 с на ответ). Остановка сервиса — `Hub.Close()`: все
  потоки получают `UNAVAILABLE`, новые подписки отклоняются тем же кодом.
- **Гонка подписки и завершения.** `watch` сначала подписывается, потом
  проверяет статус поездки: завершение между двумя шагами закроет уже
  существующую подписку, поэтому поток не может повиснуть на завершённой поездке.
- **Горутины.** Хендлер не запускает своих горутин: на каждый поток — только
  горутина gRPC, которая и выходит при закрытии. Тесты (`internal/stream/positions`,
  `internal/grpc/trip/watchpositions`) запускаются под `goleak`.
- **Ограничение.** Hub в памяти одного экземпляра: при нескольких репликах
  клиент видит только точки, сохранённые его репликой. Для этого нужна шина
  (например, топик с координатами) — вне рамок работы.
- Метрики: `tripgo.position_streams.subscribers` (gauge),
  `tripgo.position_streams.slow_clients`; длительность всего потока —
  `rpc.server.duration` с `rpc.method=.../WatchTripPositions`.

```bash
grpcurl -plaintext -d '{"trip_id":"'$TRIP_ID'"}' localhost:9091 tripgo.trip.v1.TripService/WatchTripPositions
# в другом терминале шлём координаты - они появляются в первом;
# после POST .../finish поток закрывается без ошибки
```

```bash
grpcurl -plaintext localhost:9091 list
grpcurl -plaintext -d '{"trip_id":"'$TRIP_ID'"}' localhost:9091 tripgo.trip.v1.TripService/GetTrip
grpcurl -plaintext -d '{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c","driver_id":"'$(cat /proc/sys/kernel/random/uuid)'",
  "start_point":{"latitude":59.9398,"longitude":30.3146},"end_point":{"latitude":59.929,"longitude":30.3626},"price":1450}' \
  localhost:9091 tripgo.trip.v1.TripService/CreateTrip
```

## Push Service по gRPC

Реализация гейтвея заменена, интерфейс воркера из работы 3
(`RequestPosition(ctx, driverID, tripID) error`) не менялся, поэтому из-за этого
перехода **диффа в `internal/usecase` и `internal/worker` нет**, их тесты не
правились.

- `internal/gateway/pushgrpc`: клиент создаётся один раз при старте
  (`grpc.NewClient`, соединение ленивое и переиспользуется), закрывается в shutdown;
- на каждый вызов `context.WithTimeout(PUSH_REQUEST_TIMEOUT)`, одна попытка;
- `UNAVAILABLE`, `DEADLINE_EXCEEDED` и `RESOURCE_EXHAUSTED` различаются: у каждого
  своя ошибка (`ErrUnavailable`, `ErrDeadlineExceeded`, `ErrResourceExhausted`) с
  кодом в тексте — его пишет в лог воркер, — и свой лейбл `rpc.grpc.status_code` в
  метрике `rpc.client.duration{rpc.method, rpc.grpc.status_code}`;
- контекст трейса уходит в метаданных, `request_id` — новый UUID на вызов.

**Выбор реализации.** HTTP-клиент из работы 3 оставлен и выбирается переменной
`PUSH_TRANSPORT=http` — на случай отката, если у соседа сломается gRPC. По
умолчанию `grpc`. Обе реализации удовлетворяют одному интерфейсу, выбор сделан в
`container.newPushGateway`.

## События и команды (брокер)

Клиент — franz-go (`internal/infra/kafka`), брокер — Redpanda из окружения.
Оба топика — JSON по `contracts/events/README.md`.

| | `trip.events.v1` | `trip.commands.v1` | `trip.commands.v1.dlq` |
|---|---|---|---|
| Кто пишет | сервис, при завершении поездки | вы, через Redpanda Console | сервис |
| Кто читает | внешние потребители | сервис, группа `trip-service` | человек при разборе |
| Сообщение | `TripCompletedEvent` | `CreateTripCommand` | исходное сообщение как есть |
| Ключ | `trip_id` | `driver_id` | исходный ключ |
| Заголовки | `event_type: trip.completed`, `event_id`, `content-type: application/json`, `traceparent` | `content-type: application/json` | исходные + `dlq.reason`, `dlq.error`, `dlq.original_topic`, `dlq.original_partition`, `dlq.original_offset`, `dlq.occurred_at` |

**Почему такие ключи.** Партиция выбирается по хешу ключа. Ключ `driver_id` у
команд кладёт все команды одного водителя в одну партицию, а внутри партиции
они обрабатываются строго по порядку и не параллельно — две команды на одного
водителя не гонятся друг с другом. Ключ `trip_id` у событий даёт порядок событий
одной поездки для потребителей. Случайный ключ разбросал бы команды водителя по
партициям — порядок и отсутствие гонок пропали бы. Один ключ на всех сложил бы
всё в одну партицию — пропал бы параллелизм, читать смог бы только один
экземпляр сервиса.

### Producer: `TripCompletedEvent`

`finish` после коммита транзакции публикует событие через
`producer/tripevents` (`event_id` — UUID, один на событие, тот же в теле и в
заголовке). Публикация синхронная, ждём подтверждения брокера (`acks=all`,
идемпотентный продюсер), но не дольше `BROKER_PUBLISH_TIMEOUT`. Ошибка
публикации пишется в лог уровнем `Error`, учитывается в
`tripgo.events.published{event_type="trip.completed", result="error"}` и **не**
откатывает поездку: клиент получает `200` / `OK`.

**Где может потеряться событие.** Поездка завершается в транзакции PostgreSQL, а
событие публикуется после `COMMIT`, отдельным действием — общей транзакции у бд и
брокера нет. Событие теряется, если между коммитом и подтверждением брокера:

1. брокер недоступен или не ответил за `BROKER_PUBLISH_TIMEOUT` — поездка
   завершена, события нет (видно по `result="error"` и записи в логе);
2. процесс упал или его убили (`SIGKILL`, OOM, рестарт пода) сразу после
   `COMMIT` — событие даже не попыталось уйти, и следа в метриках нет;
3. сервис остановился: shutdown ждёт текущие запросы, но если `SHUTDOWN_TIMEOUT`
   истёк посреди публикации, она обрывается.

Повторной отправки нет: состояние «событие не ушло» нигде не хранится. Это
закрывает transactional outbox (работа 5, вариант A): событие пишется в
`outbox_events` в той же транзакции, что и поездка, а отдельный publisher
досылает его.

### Consumer: `CreateTripCommand`

Группа `trip-service`, топик `trip.commands.v1`.

- **Гарантия — at-least-once.** Автокоммит выключен, оффсет коммитится вручную
  и только после обработки сообщения (`internal/infra/kafka/consumer.go`,
  `processFetches`). Если процесс упадёт между обработкой и коммитом, сообщение
  придёт снова — поэтому обработчик идемпотентный. Если бы коммитили до
  обработки, падение посреди обработки означало бы потерянную команду
  (at-most-once).
- **Идемпотентность** — таблица `processed_commands` (inbox) и
  `create.UseCase.CreateFromCommand`: `INSERT ... ON CONFLICT (command_id) DO NOTHING`
  выполняется в той же транзакции (`TxManager`), что и создание поездки, и
  **раньше** неё. Вставилась строка — команда новая; нет — это повтор: поездку не
  создаём, транзакцию откатываем, оффсет коммитим,
  `tripgo.commands.consumed{result="duplicate"}`. Внешний ключ на `trips`
  отложенный (`DEFERRABLE INITIALLY DEFERRED`), он проверяется на `COMMIT`, когда
  поездка уже вставлена. Порядок «сначала команда» важен: иначе повтор упёрся бы
  в уникальный индекс активной поездки этого водителя и выглядел бы как
  `driver_busy`. Параллельный дубль ждёт на первичном ключе коммита первого и
  получает конфликт.
- **Параллелизм.** Пачка из poll раскладывается по партициям: каждая партиция
  обрабатывается в своей горутине (не больше `CONSUMER_CONCURRENCY`
  одновременно), сообщения внутри партиции — по порядку. Следующий poll — после
  того, как пачка обработана и закоммичена. Ребалансировка не начнётся посреди
  пачки (`BlockRebalanceOnPoll`).
- **Остановка.** Poll прерывается сразу, текущее сообщение дорабатывается,
  следующие из пачки не берутся (их позиция откатывается), обработанные
  коммитятся, клиент покидает группу. Укладываемся в `SHUTDOWN_TIMEOUT`.
- **Недоступный брокер** не роняет сервис: HTTP и gRPC продолжают работать,
  ошибки fetch пишутся в лог `Warn`, клиент сам переподключается.
- **Лаг** — `tripgo.consumer.lag`: по каждой назначенной партиции high watermark
  минус следующий оффсет к обработке.

**Схема обработки ошибок:**

```
сообщение
  ├─ не JSON / нет поля / не тот тип ──────────────► DLQ (invalid_message)     ─┐
  └─ CreateFromCommand
       ├─ ok ──────────────────────────────────────► result=ok                  │
       ├─ ErrCommandProcessed (повтор) ────────────► result=duplicate           ├─► commit offset
       ├─ ValidationError (диапазоны, цена) ───────► DLQ (validation_failed)    │
       ├─ ErrDriverBusy (новая команда, конфликт) ─► DLQ (driver_busy)          │
       ├─ прочее (в т.ч. моргнувшая бд) ───────────► DLQ (processing_failed)   ─┘
       └─ сервис останавливается ──────────────────► не коммитим, придёт снова

  отправка в DLQ не удалась ─► не коммитим, позиция партиции откатывается на это
                               сообщение, через 1 с poll прочитает его снова
                               (остальные партиции не ждут)
```

### DLQ

`trip.commands.v1.dlq` создаётся окружением, сервис в него только пишет.
Сообщение уезжает как есть (ключ, тело, исходные заголовки) плюс заголовки
`dlq.*` (см. таблицу выше), запись в лог уровнем `Error`,
`tripgo.commands.consumed{result="dlq"}`, и оффсет исходного сообщения
коммитится: битое сообщение не остаётся в партиции и не блокирует следующие.

**Почему DLQ, а не бесконечный ретрай.** Партиция обрабатывается строго по
порядку: пока сообщение не обработано, оффсет не двигается, и все команды за ним
— других водителей, вполне валидные — стоят. Битое сообщение (не JSON, отрицательная
цена) не исправится от повторов никогда, значит, партиция встанет навсегда, а лаг
будет расти. DLQ убирает такое сообщение с дороги и сохраняет его вместе с
причиной для разбора. **Что делать с DLQ дальше:** алерт на рост
`result="dlq"`; человек смотрит `dlq.reason` и `dlq.error`; исправимое (бд
моргнула, водитель освободился, баг в сервисе исправлен) переотправляют в
`trip.commands.v1` — повтор безопасен, inbox отсечёт уже обработанное; мусор
удаляют. **Упрощение работы:** ретраев нет, поэтому в DLQ уходит и команда,
не прошедшая из-за временной ошибки бд, — в работе 5 перед DLQ появятся ретраи с
backoff.

### Как проверить брокер

```bash
# событие о завершении
curl -sS -X POST localhost:8080/api/v1/trips/$TRIP_ID/finish
rpk topic consume trip.events.v1 --num 1 --brokers "$BROKER_BROKERS"

# команды шлёт make send-command (cmd/sendcommand) или Redpanda Console
# (URL из `tripgoctl connect`), топик trip.commands.v1, ключ = driver_id:
make send-command                        # 1) валидная - появилась поездка
make send-command ARGS="-repeat 2"       # 2) дубль - поездка одна, в логе "already processed"
make send-command ARGS="-invalid"        # 3) без обязательных полей - уехала в DLQ:
rpk topic consume trip.commands.v1.dlq --num 1 --brokers "$BROKER_BROKERS"

rpk group describe trip-service --brokers "$BROKER_BROKERS"   # лаг уходит в ноль
```

Пример валидной команды (поменяйте `command_id` и `driver_id`):

```json
{"command_id":"3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73",
 "user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c",
 "driver_id":"8860b315-ec86-42eb-a17c-7c163d721ff5",
 "start_point":{"latitude":59.9398,"longitude":30.3146},
 "end_point":{"latitude":59.9290,"longitude":30.3626},
 "price":1450,"issued_at":"2026-08-24T12:00:00Z"}
```

### Трассировка через брокер

Продюсер создаёт спан `publish <topic>` (`messaging.destination.name`) и кладёт
контекст трейса в заголовки сообщения (`traceparent`), консьюмер достаёт его и
продолжает трейс спаном `process <topic>`, внутри которого идут запросы в бд.
Для DLQ контекст проставляется заново. Команды, положенные руками через Console,
`traceparent` не несут — для них трейс начинается в консьюмере.

**Сквозной трейс в Jaeger.** `make send-command` (`cmd/sendcommand`) запускает
ту же телеметрию, что и сервис, под именем `trip-command-sender`, открывает
корневой спан `send-command` и отправляет команду через `kafka.Producer` — тот
создаёт спан `publish trip.commands.v1` и кладёт `traceparent` в заголовки.
Утилита печатает `trace_id`; в Jaeger (URL из `tripgoctl connect`) по нему один
трейс на два сервиса:

```
trip-command-sender  send-command
trip-command-sender    publish trip.commands.v1
trip-service             process trip.commands.v1
trip-service               запросы в бд: processed_commands, проверка водителя, insert trips (спаны otelpgx)
```

С `ARGS="-invalid"` в том же трейсе под `process` будет `publish trip.commands.v1.dlq`.
Для событий путь тот же: HTTP- или gRPC-запрос `finish` → `UPDATE trips` →
`publish trip.events.v1`, `traceparent` уходит в заголовки события.

## API

| Метод | Путь | Ответы |
|---|---|---|
| `POST` | `/api/v1/trips` | `201`, `400`, `409`, `500` |
| `GET` | `/api/v1/trips/{tripId}` | `200`, `400`, `404`, `500` |
| `POST` | `/api/v1/trips/{tripId}/finish` | `200`, `400`, `404`, `409`, `500` |
| `POST` | `/api/v1/trips/{tripId}/positions` | `201`, `400`, `404`, `409`, `500` |
| `GET` | `/api/v1/trips/{tripId}/positions` | `200`, `400`, `404`, `500` |
| `GET` | `/health` | `200` |
| `GET` | `/ready` | `200`, `503` |

Ошибки отдаются по RFC 9457 в `application/problem+json`. Клиенту нужно
ориентироваться на поле `code`:

| HTTP | `code` | Когда |
|---|---|---|
| 400 | `invalid_request` | тело не прошло валидацию или `tripId` не UUID |
| 404 | `trip_not_found` | поездки нет |
| 409 | `trip_completed` | поездка уже завершена |
| 409 | `driver_busy` | у водителя уже есть активная поездка |
| 500 | `internal_error` | всё остальное (подробности только в логе) |

`/health` и `/ready` отдают `application/json` (схема `HealthResponse`).
`/health` отвечает, пока жив процесс, и в бд не ходит. `/ready` делает `Ping` базы
и отвечает `503`, если она недоступна. Поэтому оркестратор не перезапускает
сервис из-за недоступной базы, а просто перестаёт слать на него трафик.

Незаполненные необязательные поля (`finished_at`, `last_position_at`) в ответе
опускаются: в контракте они `nullable` и необязательные, так генерирует код
`oapi-codegen`.

## Решения

**Строгий RFC 3339** (`internal/timeformat`). `recorded_at` в HTTP и `issued_at` в
командах разбираются не через `time.Time.UnmarshalJSON`: `time.Parse` принимает
часы смещения до 24 и минуты до 60 включительно, и `2026-09-01T10:05:00+03:60`
сохранился бы как `+04:00`. По RFC 3339 часы смещения 00–23, минуты 00–59,
иначе `400 invalid_request` (команда — в DLQ с `invalid_message`). В gRPC время
приходит как `google.protobuf.Timestamp` без смещения, там проверять нечего.

**Менеджер транзакций** (`internal/infra/postgres/transaction`). `Do(ctx, fn)` открывает
транзакцию, кладёт её в `context` и вызывает `fn` с обогащённым контекстом. Если
`fn` вернула `nil`, делается `COMMIT`; если ошибку или паникнула, `ROLLBACK`, а
ошибка или паника пробрасываются дальше. Репозиторий достаёт исполнителя из
контекста: есть транзакция — работает через неё, нет — через пул. Транзакция не
передаётся аргументом. Вложенный `Do` видит транзакцию в контексте и
переиспользует её, вторая не открывается. Откат выполняется с контекстом без
отмены (`context.WithoutCancel`) и своим таймаутом, чтобы он прошёл, даже если
запрос уже отменён.

**Уровень изоляции — `READ COMMITTED`.** Оба инварианта держатся самой базой, а
не изоляцией транзакций, поэтому более строгие уровни не нужны (они добавили бы
ошибки сериализации и повторы): запрет двух активных поездок обеспечивает
уникальный индекс, а от двойного завершения защищает блокировка строки через
`SELECT ... FOR UPDATE` в транзакции (подробнее в разделе ниже). Уровень задаётся явно при старте транзакции в `Do`.

**Запрет двух активных поездок у водителя.** Частичный уникальный индекс
`trips_one_active_per_driver_idx ON trips (driver_id) WHERE status = 'active'`.
Проверка `SELECT` перед `INSERT` не годится: при параллельных запросах оба
пройдут её до вставки. С индексом второй `INSERT` ждёт первый и после его
коммита получает ошибку `23505`, которую репозиторий превращает в
`domain.ErrDriverBusy`, а хендлер — в `409 driver_busy`. Индекс освобождается,
когда поездка завершается.

**Защита от гонки в `finish`.** Поездка читается через `SELECT ... FOR UPDATE`
внутри транзакции, строка блокируется до коммита. Второй параллельный вызов
дожидается первого, читает уже `completed` и получает `409 trip_completed`.
`finished_at` второй раз не перезаписывается, а «поездки нет» (`404`) и «уже
завершена» (`409`) различаются самим чтением.

**Журнал статусов.** `trip_status_history` пишется в той же транзакции и при
создании (`from_status = NULL`, `to_status = active`), и при завершении.

**Валидация.** Выполняется до обращения к бд: поля обязательны (проверяются по
сырому JSON, `null` считается отсутствием), неизвестные поля запрещены,
UUID непустые, координаты в допустимых диапазонах, `price >= 0`. Цена хранится в
целых рублях (`bigint`), как в контракте.

**Остановка.** По `SIGINT`/`SIGTERM` сервис перестаёт принимать новые запросы,
дожидается текущих и закрывает пул соединений. Весь останов укладывается в
`SHUTDOWN_TIMEOUT`, по его истечении сервис выходит с кодом 1 и пишет об этом
в лог.

## Как проверить

```bash
tripgoctl environment start && make migrate && make run
```

Нужен `jq` (`sudo apt install jq`). На одного водителя разрешена только одна
активная поездка, поэтому для каждого прогона берём нового водителя:

```bash
# новый водитель и тело запроса (Linux/WSL)
DRIVER_ID=$(cat /proc/sys/kernel/random/uuid)
cat > /tmp/trip.json <<JSON
{"user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c",
 "driver_id":"$DRIVER_ID",
 "start_point":{"latitude":59.9398,"longitude":30.3146},
 "end_point":{"latitude":59.9290,"longitude":30.3626},
 "price":1450}
JSON

# создание: 201 и заголовок Location; id поездки сохраняем в TRIP_ID
TRIP_ID=$(curl -sS -X POST localhost:8080/api/v1/trips \
  -H 'content-type: application/json' -d @/tmp/trip.json | jq -r .id)
echo "$TRIP_ID"          # должен быть UUID, а не пусто и не null

# повтор на том же водителе: 409 driver_busy
curl -sS -i -X POST localhost:8080/api/v1/trips \
  -H 'content-type: application/json' -d @/tmp/trip.json

# получение: 200
curl -sS localhost:8080/api/v1/trips/$TRIP_ID | jq

# завершение и повторное завершение: 200, затем 409 trip_completed
curl -sS -i -X POST localhost:8080/api/v1/trips/$TRIP_ID/finish
curl -sS -i -X POST localhost:8080/api/v1/trips/$TRIP_ID/finish

# tripId не UUID: 400 invalid_request
curl -sS -i localhost:8080/api/v1/trips/abc
```

Если `echo "$TRIP_ID"` печатает пустую строку или `null`, значит, создание не
прошло (скорее всего, `409 driver_busy` на уже занятом водителе) — запустите
первый блок заново с новым `DRIVER_ID`.

Гонка на создании (для нового водителя — ровно один `201`, остальные `409`):

```bash
DRIVER_ID=$(cat /proc/sys/kernel/random/uuid)
sed -i "s/\"driver_id\":\"[^\"]*\"/\"driver_id\":\"$DRIVER_ID\"/" /tmp/trip.json
seq 20 | xargs -P20 -I{} curl -s -o /dev/null -w '%{http_code}\n' \
  -X POST localhost:8080/api/v1/trips -H 'content-type: application/json' \
  -d @/tmp/trip.json | sort | uniq -c
```

Атомарность создания: временно добавить в `trip_status_history` ограничение,
из-за которого вторая вставка упадёт, и убедиться, что в `trips` ничего не
осталось.

```sql
ALTER TABLE trip_status_history
    ADD CONSTRAINT tmp_fail CHECK (reason <> 'trip created') NOT VALID;
-- создать поездку: ответ 500, а select count(*) from trips; не вырос
ALTER TABLE trip_status_history DROP CONSTRAINT tmp_fail;
```

Прочее: `make migrate-down` откатывает последнюю миграцию (повторить для обеих);
`/ready` отдаёт `503`, если остановить PostgreSQL, и снова `200` после старта;
по `SIGTERM` сервис дожидается текущего запроса и выходит за `SHUTDOWN_TIMEOUT`.

## Что не входит в эту работу

Ретраи, rate limiting и outbox — работа 5. Задания со звёздочкой работы 1
(идемпотентность `Idempotency-Key`, `Dockerfile`, мутационное тестирование) не
делались: заголовок `Idempotency-Key` сейчас игнорируется. Обе звёздочки работы 4
сделаны: `WatchTripPositions` (server streaming) и сквозной трейс
`publish → process → бд` через W3C TraceContext (`make send-command`).
Hub потоков живёт в памяти одного экземпляра — раздача координат между
репликами не входит.
