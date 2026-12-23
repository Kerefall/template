## Лабораторная работа 2. Архитектура, качество кода и observability

Новых ручек и миграций нет, контракт `contracts/` не менялся. Снаружи сервис ведёт
себя так же, как после работы 1. Внутри код разложен по слоям, покрыт тестами,
проходит линтер и отдаёт трейсы, метрики и логи с `trace_id`.

### Схема слоёв

```
cmd/service/main.go        конфиг -> container.New -> Run, ждёт сигнала
internal/
  config/                  разбор и валидация env
  container/               создаёт все зависимости (единственное место сборки)
  domain/trip/             модель поездки, Finish, ошибки домена
  model/                   структуры между слоями
  usecase/trip/{create,get,finish}/   сценарии + contract.go + моки
  http/
    trip/{create,get,finish}/         хендлеры + contract.go + моки
    health/, ready/
    domainerror/           единственное место "ошибка -> Problem"
    middleware/            Recover -> Tracing -> Logging -> Metrics
    router/
  repository/trip/         PostgreSQL (pgx + squirrel)
  infra/postgres/          пул pgx, трейсинг запросов
  infra/postgres/transaction/  менеджер транзакций
  infra/telemetry/         OpenTelemetry и slog
```

Зависимости направлены внутрь: транспорт и репозитории знают про usecase,
usecase знает про домен, домен не знает ни про кого. Это проверяет `depguard`
в `.golangci.yml`, плюс `make check-layers`.

### Принятые решения

- **Интерфейсы объявляет потребитель.** `tripRepository`, `txManager`, `metrics`
  лежат в `contract.go` пакета usecase, `usecase` - в пакете хендлера. Они узкие и
  неэкспортируемые, моки генерирует `mockgen` по `go:generate`. Когда появится
  второй транспорт, usecase не меняются.
- **Сборка вручную в `container`**, без DI-фреймворка. Только там встречаются
  `postgres.NewPool` и конструкторы репозиториев.
- **Ошибки.** Доменные ошибки лежат в `domain/trip`, один `switch` по
  `errors.Is/As` живёт в `domainerror.Problem`. Внутренние детали клиенту не
  отдаются, они попадают в лог и в спан.
- **Гонка в `finish`.** `SELECT ... FOR UPDATE` внутри транзакции: второе
  завершение дожидается первого и получает `409 trip_completed`.
- **Уровень изоляции `READ COMMITTED`.** Инварианты держит сама база: частичный
  уникальный индекс (один активный заказ на водителя) и блокировка строки.
- **Время приходит в usecase зависимостью**, поэтому `started_at` и `finished_at`
  в тестах проверяются точно.
- **Спаны БД - `otelpgx` на уровне пула**, а метрику `db.client.operation.duration`
  и атрибуты `db.*` добавляет собственный трейсер. Метрики `otelpgx` выключены,
  чтобы запрос не считался дважды.
- **`http.route` в метриках и спанах - шаблон маршрута**, а не путь с `tripId`:
  иначе на каждую поездку создавалась бы отдельная временная серия.
- **Middleware** записывают лог и метрики запроса даже при панике и пробрасывают её
  к `Recover`.
- Отступления от раскладки курса: `health` и `ready` лежат в `http/` рядом с
  ручками поездок, общий помощник ответа вынесен в `http/respond`.

### Тесты

- Домен: table-driven, без моков.
- Usecase: gomock, все сценарии из п. 5 (успех, занятый водитель, завершение,
  повторное завершение, поездка не найдена).
- Хендлеры: `httptest` и мок usecase (в том числе 400 `invalid_request` и 500 без
  деталей ошибки в теле).
- Маппинг ошибок и middleware `Recover`: table-driven тесты.
- Интеграционные (`make test-integration`, тег `integration`): реальный PostgreSQL,
  каждый тест создаёт своего водителя и убирает за собой, есть тест на откат
  транзакции при ошибке второй вставки.
- Покрытие `internal/usecase/...` и `internal/domain/...` по `make test`: **100%**.

### Observability

Трейс `POST /api/v1/trips` в Jaeger: корневой спан запроса и отдельный спан на
каждое обращение к базе, у `INSERT` видны `db.operation.name` и
`db.collection.name`.

![Трейс создания поездки в Jaeger](https://raw.githubusercontent.com/Kerefall/template/a65e8dddd66e3a57da7609aea560a5dfb212e707/lab2/jaeger-trace.png)

По `trace_id` из лога находится этот же трейс (`73a40ad...`):

```json
{"level":"INFO","msg":"request handled","service":"trip-service","method":"POST","route":"/api/v1/trips","status":201,"duration_ms":3,"trace_id":"73a40ada8be6df66c75f82310323c99d","span_id":"544326003313bbb1"}
```

Метрики в Grafana под нагрузкой: счётчики поездок, запросы по маршруту и статусу,
p95 ответа и запросов к базе. В `http.route` только шаблон маршрута.

![Метрики сервиса в Grafana](https://raw.githubusercontent.com/Kerefall/template/a65e8dddd66e3a57da7609aea560a5dfb212e707/lab2/grafana.png)

Коллектор останавливался под нагрузкой: за 25 секунд сервис создал 120 поездок без
единого ответа 5xx, `/ready` отвечал 200, а ошибки экспорта попали в лог уровнем
`WARN`. После запуска коллектора метрики снова пошли.

Скриншоты сняты на образах и конфигах окружения курса (коллектор, Jaeger,
Prometheus, Grafana, PostgreSQL), запущенных в Docker без `tripgoctl`.

### Проверено локально

- [x] `make generate` воспроизводится без изменений
- [x] `make lint`
- [x] `make test`
- [x] `make test-integration`
- [x] `make check-layers`

### Со звёздочкой: мутационное тестирование

| Инструмент | Мутантов | Убито до | Выжило до | Убито после | Выжило после |
|---|---|---|---|---|---|
| `gremlins` | 27 | 23 | 4 | 27 | 0 |
| `go-mutesting` | 48 | 32 | 16 | 46 | 2 |

Главная находка: тесты не замечали, если `finish` игнорирует ошибку `Update` или
записи журнала. Закрыто тестом `TestFinish_WriteErrorFailsWholeTx`. Границы
координат закрыты тестом `TestNew_CoordinateBoundaries`. Двое выживших - удаление
записи в лог, почему они оставлены, написано в `docs/mutation-testing.md`.
