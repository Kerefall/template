-include .env
export

.PHONY: generate migrate migrate-down run send-command test test-integration lint fmt check-layers

# OpenAPI-код, protobuf/gRPC-код и моки (всё коммитится).
# protoc не нужен: buf и плагины protoc-gen-go, protoc-gen-go-grpc подключены
# в go.mod как инструменты (go tool ...), конфиг - buf.yaml и buf.gen.yaml.
generate:
	go tool oapi-codegen \
		-config api/oapi-codegen.yaml \
		contracts/openapi/trip-service.openapi.yaml
	go tool buf generate
	go generate ./...

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

run:
	go run ./cmd/service

# Отправить CreateTripCommand с traceparent (трейс виден в Jaeger целиком).
# Флаги: make send-command ARGS="-repeat 2" или ARGS="-invalid".
send-command:
	go run ./cmd/sendcommand $(ARGS)

# Все тесты с -race, включая интеграционные на PostgreSQL (тег integration):
# нужна база (tripgoctl environment start) и make migrate. Покрытие считается
# по usecase и domain и печатается в конце.
test:
	go test -race -count=1 -tags=integration \
		-coverprofile=coverage.out \
		-coverpkg=./internal/usecase/...,./internal/domain/... \
		./...
	@go tool cover -func=coverage.out | tail -n 1

# Интеграционные тесты: нужны база и брокер (tripgoctl environment start) и make migrate.
test-integration:
	go test -race -count=1 -tags=integration ./internal/repository/... ./internal/infra/kafka/...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

# Домен не должен тянуть инфраструктуру.
check-layers:
	@! go list -deps ./internal/domain/... | grep -E 'jackc/pgx|go-chi|net/http|opentelemetry' \
		&& echo "domain: ok" || (echo "НАРУШЕНИЕ: domain импортирует инфраструктуру" && exit 1)
