-include .env
export

.PHONY: generate migrate migrate-down run test test-integration lint fmt check-layers mutation

# OpenAPI-код и моки (mocks_test.go рядом с кодом, коммитятся).
generate:
	go tool oapi-codegen \
		-config api/oapi-codegen.yaml \
		contracts/openapi/trip-service.openapi.yaml
	go generate ./...

migrate:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" up

migrate-down:
	go tool goose -dir migrations postgres "$(DATABASE_URL)" down

run:
	go run ./cmd/service

# Все тесты с -race; покрытие считается по usecase и domain и печатается в конце.
test:
	go test -race -count=1 \
		-coverprofile=coverage.out \
		-coverpkg=./internal/usecase/...,./internal/domain/... \
		./...
	@go tool cover -func=coverage.out | tail -n 1

# Интеграционные тесты репозитория: нужна база (tripgoctl environment start) и make migrate.
test-integration:
	go test -race -count=1 -tags=integration ./internal/repository/...

lint:
	golangci-lint run ./...

fmt:
	golangci-lint fmt ./...

# Домен не должен тянуть инфраструктуру.
check-layers:
	@! go list -deps ./internal/domain/... | grep -E 'jackc/pgx|go-chi|net/http|opentelemetry' \
		&& echo "domain: ok" || (echo "НАРУШЕНИЕ: domain импортирует инфраструктуру" && exit 1)

GREMLINS     = github.com/go-gremlins/gremlins/cmd/gremlins@v0.10.1
GO_MUTESTING = github.com/avito-tech/go-mutesting/cmd/go-mutesting@v0.0.0-20261002081621-9ce5f731e321

# Мутационное тестирование domain и usecase, разбор - в docs/mutation-testing.md.
# go-mutesting кладёт в корень report.json, он в .gitignore.
mutation:
	go run $(GREMLINS) unleash ./internal/domain
	go run $(GREMLINS) unleash ./internal/usecase
	go run $(GO_MUTESTING) ./internal/domain/... ./internal/usecase/... | grep -v '^PASS'
