# ---------- frontend ----------
FROM node:22-alpine AS frontend

WORKDIR /build/web

# 1. Зависимости отдельным слоем (кешируется по package-lock.json)
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund

# 2. Исходники — этот слой инвалидируется при любом изменении в web/
COPY web/ ./

ARG APP_REVISION

# 3. Принудительно чистим возможный старый dist и собираем заново
RUN rm -rf dist build out .vite && \
    npm run build && \
    index_checksum=$(sha256sum dist/index.html) && \
    printf '%s\n%s\n' "${APP_REVISION:-local}" "${index_checksum%% *}" > dist/release.txt && \
    echo "--- dist contents ---" && \
    find dist -maxdepth 2 -type f | sort | head -50

# ---------- backend ----------
FROM golang:1.26.0-alpine3.22 AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Копируем свежий dist ПОВЕРХ того, что могло попасть из COPY . .
# (на случай, если .dockerignore не исключает web/dist)
COPY --from=frontend /build/web/dist/ ./web/dist/

# Убеждаемся, что go:embed видит именно свежий dist
RUN echo "--- web/dist in builder ---" && \
    find ./web/dist -maxdepth 2 -type f | sort | head -50 && \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-w -s" -o /build/bin/app ./cmd

# ---------- runtime ----------
FROM alpine:3.22.1

RUN apk add --no-cache ca-certificates tzdata && \
    addgroup -g 1000 appuser && \
    adduser -D -u 1000 -G appuser appuser

WORKDIR /app

COPY --from=builder /build/bin/app /app/app
COPY --from=builder /build/configs/ /app/configs/

RUN mkdir -p /app/data && chown -R appuser:appuser /app/data
VOLUME /app/data

USER appuser

EXPOSE 8080

ENV CONFIG_PATH=/app/configs/config.prod.yml

ENTRYPOINT ["/app/app"]
