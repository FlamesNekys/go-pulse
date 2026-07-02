# syntax=docker/dockerfile:1
# Аргумент SERVICE выбирает, какой бинарь собрать: api | notifier | bot.
FROM golang:1.26.4-alpine AS build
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