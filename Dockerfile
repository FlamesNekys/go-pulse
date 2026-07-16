# Аргумент SERVICE выбирает, какой бинарь собрать: api | notifier | bot.
# (Директиву `# syntax=docker/dockerfile:1` убрали намеренно: этот Dockerfile
# не использует BuildKit-only синтаксис, а её наличие заставляло Docker тянуть
# frontend-образ docker/dockerfile:1 из Docker Hub — на нестабильной сети это
# падало с TLS handshake timeout ещё до сборки.)
FROM golang:1.26.5-alpine AS build
ARG SERVICE=api
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/app ./cmd/${SERVICE}

FROM gcr.io/distroless/static-debian12:nonroot AS run
COPY --from=build /out/app /app
USER nonroot:nonroot
ENTRYPOINT ["/app"]