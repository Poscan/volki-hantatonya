FROM node:22-alpine AS frontend

WORKDIR /build/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM golang:1.26.0-alpine3.22 AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=frontend /build/web/dist/ ./web/dist/

# Готовый фронт встраивается в бинарник через go:embed.
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /build/bin/app ./cmd

FROM alpine:3.22.1

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 1000 appuser && \
    adduser -D -u 1000 -G appuser appuser

WORKDIR /app

COPY --from=builder /build/bin/app /app/app
COPY --from=builder /build/configs/ /app/configs/

# кэш дорожной сети OSM: смонтируйте том, чтобы не выгружать дороги при каждом старте
RUN mkdir -p /app/data && chown -R appuser:appuser /app/data
VOLUME /app/data

USER appuser

EXPOSE 8080

ENV CONFIG_PATH=/app/configs/config.prod.yml

ENTRYPOINT ["/app/app"]
