# Сборка из корня репозитория: docker build -f deploy/Dockerfile -t trip-service:local .

FROM golang:1.26-alpine AS build
WORKDIR /src

# Зависимости отдельным слоем: он пересобирается только при изменении go.mod/go.sum.
COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

# CGO_ENABLED=0 - статический бинарь, в distroless/static нет libc.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/trip-service ./cmd/service

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/trip-service /trip-service

# nonroot задан и в базовом образе, но здесь это видно явно.
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/trip-service"]
