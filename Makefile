# ============================================
# Конфигурация
# ============================================

BINARY_NAME := surgut-transit
SRC := $(shell pwd)

# Proto
PROTO_DIR := $(SRC)/api
PROTO_FILES = $(shell find $(PROTO_DIR) -type f -name '*.proto')
GENERATED_DIR := $(SRC)/pkg/generated/api
PROTO_VENDOR_DIR := temp/vendor-proto
LOCAL_BIN := $(SRC)/temp/bin

PROTO_INCLUDES := -I=$(PROTO_DIR) -I=$(PROTO_VENDOR_DIR)

# Версии генераторов совпадают с версиями рантайма в go.mod
PROTOC_GEN_GO_VERSION := v1.36.12
PROTOC_GEN_GO_GRPC_VERSION := v1.6.2
PROTOC_GEN_GRPC_GATEWAY_VERSION := v2.32.0

# Внешние proto: версии и контрольные суммы sha256
GOOGLEAPIS_VERSION := 9415ba048aa587b1b2df2b96fc00aa009c831597
GRPCGATEWAY_VERSION := 8515b77c18d72d67e8b8803390b353fbe8f88a14
PROTOVALIDATE_VERSION := 4baed765070e580226a0a30bf2a357cc027dc1f7

PROTO_ANNOTATIONS_SHA256 := e79ea741cb605a65e78ca322174764a4af9fde1962c1631e12b84c4934ba9a6c
PROTO_HTTP_SHA256 := 4a4d9be6a5c7f1989c93c25c71b48ff1b401645790b8b978ad34d579e29c4a2a
PROTO_GRPCGATEWAY_OPENAPIV2_SHA256 := ca1833903416822ad9540529f727b0010d77ecaf6987ae8b15f3b6acb005b6e8
PROTO_GRPCGATEWAY_ANNOTATIONS_SHA256 := 1f8e23ce506c358349d5ce0e54c336e3b2f3bf17c5d9e7d965e24a6e3429c2c9
PROTO_VALIDATE_SHA256 := a1dc1163ebac930b3b070655b91f2bc78df8b4aea940021661fe5ec7904a7b88

.DEFAULT_GOAL := help

# ============================================
# Основные команды
# ============================================

## help: Список команд
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/## /  /'

## init: Инструменты, генерация proto, зависимости
init: install-tools generate tidy
	@echo "✅ Инициализация завершена"

## frontend: Собрать интерфейс Vue для встраивания в Go
.PHONY: frontend
frontend: web/node_modules/.package-lock.json
	@npm --prefix web run build

web/node_modules/.package-lock.json: web/package.json web/package-lock.json
	@npm --prefix web ci

## build: Собрать интерфейс и встроить его в бинарник Go
build: frontend
	@mkdir -p bin
	@go build -o bin/$(BINARY_NAME) ./cmd
	@echo "✅ Собрано: bin/$(BINARY_NAME)"

## run: Запуск; при первом старте дороги Сургута выгружаются из Overpass в data/
run: frontend
	@go run ./cmd -config configs/config.dev.yml

## start: Полный запуск с нуля: проверка protoc, плагины и сторонние proto (если их нет), генерация, зависимости, тесты, сборка и старт
start:
	@command -v protoc >/dev/null || { echo "❌ protoc не найден: brew install protobuf"; exit 1; }
	@test -x $(LOCAL_BIN)/protoc-gen-go -a -x $(LOCAL_BIN)/protoc-gen-go-grpc \
		-a -x $(LOCAL_BIN)/protoc-gen-grpc-gateway -a -x $(LOCAL_BIN)/protoc-gen-openapiv2 \
		|| $(MAKE) install-tools
	@test -f $(PROTO_VENDOR_DIR)/buf/validate/validate.proto -a -f $(PROTO_VENDOR_DIR)/google/api/annotations.proto \
		|| $(MAKE) proto-vendor
	@$(MAKE) generate-proto
	@go mod tidy
	@go test ./...
	@$(MAKE) build
	@echo "🚌 Старт: http://localhost:$${SERVER_PORT:-8080}/app/ (первый запуск выгружает дороги из OSM, 1–3 минуты)"
	@./bin/$(BINARY_NAME) -config $${CONFIG_PATH:-configs/config.dev.yml}

## osm-refresh: Удалить кэш дорожной сети — при следующем запуске выгрузится заново
osm-refresh:
	@rm -f data/surgut-roads.osm.bin data/surgut-roads.osm.json.gz
	@echo "✅ Кэш OSM удалён"

## test: Тесты
test:
	@go test -race ./...

## lint: Линтер
lint:
	@golangci-lint run ./...

## fmt: Форматирование
fmt:
	@gofumpt -l -w cmd internal pkg/apierror pkg/config pkg/errs pkg/geo pkg/grpc pkg/logger pkg/osm
	@goimports -w cmd internal pkg/apierror pkg/config pkg/errs pkg/geo pkg/grpc pkg/logger pkg/osm

## tidy: Обновление зависимостей
tidy:
	@go mod tidy

## clean: Удаление сборки и сгенерированного кода
clean:
	@rm -rf bin/ $(GENERATED_DIR)
	@rm -rf web/dist/.vite web/dist/assets web/dist/index.html

# ============================================
# Генерация кода
# ============================================

## generate: Генерация gRPC, gRPC-Gateway и swagger из proto
generate: proto-vendor generate-proto

generate-proto:
	@rm -rf $(GENERATED_DIR)
	@mkdir -p $(GENERATED_DIR)
	@protoc \
		$(PROTO_INCLUDES) \
		--plugin=protoc-gen-go=$(LOCAL_BIN)/protoc-gen-go \
		--plugin=protoc-gen-go-grpc=$(LOCAL_BIN)/protoc-gen-go-grpc \
		--plugin=protoc-gen-grpc-gateway=$(LOCAL_BIN)/protoc-gen-grpc-gateway \
		--plugin=protoc-gen-openapiv2=$(LOCAL_BIN)/protoc-gen-openapiv2 \
		--go_out=$(GENERATED_DIR) --go_opt=paths=source_relative \
		--go-grpc_out=$(GENERATED_DIR) --go-grpc_opt=paths=source_relative \
		--grpc-gateway_out=$(GENERATED_DIR) --grpc-gateway_opt=paths=source_relative \
		--openapiv2_out=$(GENERATED_DIR) \
		--openapiv2_opt=allow_merge=true \
		--openapiv2_opt=merge_file_name=api \
		--openapiv2_opt=json_names_for_fields=false \
		--openapiv2_opt=disable_default_errors=true \
		--openapiv2_opt=disable_service_tags=true \
		$(PROTO_FILES)
	@echo "✅ Proto сгенерированы в $(GENERATED_DIR)"

## proto-vendor: Загрузка сторонних proto в temp/vendor-proto с проверкой sha256
proto-vendor:
	@mkdir -p $(PROTO_VENDOR_DIR)/google/api $(PROTO_VENDOR_DIR)/protoc-gen-openapiv2/options $(PROTO_VENDOR_DIR)/buf/validate
	@curl -sSfL -o $(PROTO_VENDOR_DIR)/google/api/annotations.proto https://raw.githubusercontent.com/googleapis/googleapis/$(GOOGLEAPIS_VERSION)/google/api/annotations.proto
	@curl -sSfL -o $(PROTO_VENDOR_DIR)/google/api/http.proto https://raw.githubusercontent.com/googleapis/googleapis/$(GOOGLEAPIS_VERSION)/google/api/http.proto
	@curl -sSfL -o $(PROTO_VENDOR_DIR)/protoc-gen-openapiv2/options/openapiv2.proto https://raw.githubusercontent.com/grpc-ecosystem/grpc-gateway/$(GRPCGATEWAY_VERSION)/protoc-gen-openapiv2/options/openapiv2.proto
	@curl -sSfL -o $(PROTO_VENDOR_DIR)/protoc-gen-openapiv2/options/annotations.proto https://raw.githubusercontent.com/grpc-ecosystem/grpc-gateway/$(GRPCGATEWAY_VERSION)/protoc-gen-openapiv2/options/annotations.proto
	@curl -sSfL -o $(PROTO_VENDOR_DIR)/buf/validate/validate.proto https://raw.githubusercontent.com/bufbuild/protovalidate/$(PROTOVALIDATE_VERSION)/proto/protovalidate/buf/validate/validate.proto
	@echo "$(PROTO_ANNOTATIONS_SHA256)  $(PROTO_VENDOR_DIR)/google/api/annotations.proto" | shasum -a 256 -c
	@echo "$(PROTO_HTTP_SHA256)  $(PROTO_VENDOR_DIR)/google/api/http.proto" | shasum -a 256 -c
	@echo "$(PROTO_GRPCGATEWAY_OPENAPIV2_SHA256)  $(PROTO_VENDOR_DIR)/protoc-gen-openapiv2/options/openapiv2.proto" | shasum -a 256 -c
	@echo "$(PROTO_GRPCGATEWAY_ANNOTATIONS_SHA256)  $(PROTO_VENDOR_DIR)/protoc-gen-openapiv2/options/annotations.proto" | shasum -a 256 -c
	@echo "$(PROTO_VALIDATE_SHA256)  $(PROTO_VENDOR_DIR)/buf/validate/validate.proto" | shasum -a 256 -c

# ============================================
# Инструменты
# ============================================

## install-tools: protoc-плагины в temp/bin (protoc ставится отдельно: brew install protobuf)
install-tools:
	@mkdir -p $(LOCAL_BIN)
	GOBIN=$(LOCAL_BIN) go install google.golang.org/protobuf/cmd/protoc-gen-go@$(PROTOC_GEN_GO_VERSION)
	GOBIN=$(LOCAL_BIN) go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@$(PROTOC_GEN_GO_GRPC_VERSION)
	GOBIN=$(LOCAL_BIN) go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-grpc-gateway@$(PROTOC_GEN_GRPC_GATEWAY_VERSION)
	GOBIN=$(LOCAL_BIN) go install github.com/grpc-ecosystem/grpc-gateway/v2/protoc-gen-openapiv2@$(PROTOC_GEN_GRPC_GATEWAY_VERSION)

.PHONY: help init build run start osm-refresh test lint fmt tidy clean generate generate-proto proto-vendor install-tools
