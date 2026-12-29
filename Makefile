GO ?= go
PROTOC ?= protoc

SESSION ?=
YEAR ?=
CACHE ?= data/session-$(SESSION).json
SPEED ?= 10x
TIMINGD_HOST ?= 127.0.0.1
TIMINGD_PORT ?= 50051
TIMINGD_ADDR ?= $(TIMINGD_HOST):$(TIMINGD_PORT)
GATEWAY_ADDR ?= :8080

.PHONY: help sessions cache build timingd gateway up run proto check

help:
	@printf '%s\n' \
	  'make sessions YEAR=2025                  OpenF1のセッション一覧' \
	  'make cache SESSION=<key>                 セッションデータをJSONに保存' \
	  'make up SESSION=<key> [SPEED=10x]        timingdとgatewayをまとめて起動' \
	  'make timingd CACHE=<path> [SPEED=10x]    timingdだけ起動' \
	  'make gateway [TIMINGD_ADDR=host:port]    gatewayだけ起動' \
	  'make build                              実行バイナリをbin/に作成' \
	  'make proto                              protobuf/gRPC-Goコードを生成' \
	  'make check                              buildとvetを実行'

sessions:
	$(GO) run ./cmd/f1data sessions $(if $(YEAR),-year $(YEAR),)

cache:
	@test -n "$(SESSION)" || (echo 'SESSIONを指定してください: make cache SESSION=<key>' >&2; exit 1)
	$(GO) run ./cmd/f1data cache -session "$(SESSION)" -out "$(CACHE)"

build:
	mkdir -p bin
	$(GO) build -o bin/f1data ./cmd/f1data
	$(GO) build -o bin/timingd ./cmd/timingd
	$(GO) build -o bin/gateway ./cmd/gateway

timingd:
	@test -f "$(CACHE)" || (echo 'キャッシュがありません。先に make cache SESSION=<key> を実行してください' >&2; exit 1)
	$(GO) run ./cmd/timingd -cache "$(CACHE)" -speed "$(SPEED)" -listen "$(TIMINGD_ADDR)"

gateway:
	$(GO) run ./cmd/gateway -timingd "$(TIMINGD_ADDR)" -listen "$(GATEWAY_ADDR)"

up run: build
	@test -f "$(CACHE)" || (echo 'キャッシュがありません。先に make cache SESSION=<key> を実行してください' >&2; exit 1)
	@set -eu; \
	  ./bin/timingd -cache "$(CACHE)" -speed "$(SPEED)" -listen "$(TIMINGD_ADDR)" & timingd_pid=$$!; \
	  trap 'kill "$$timingd_pid" 2>/dev/null || true' EXIT INT TERM; \
	  attempt=0; \
	  until nc -z "$(TIMINGD_HOST)" "$(TIMINGD_PORT)"; do \
	    if ! kill -0 "$$timingd_pid" 2>/dev/null; then wait "$$timingd_pid"; exit 1; fi; \
	    attempt=$$((attempt + 1)); \
	    if [ "$$attempt" -ge 40 ]; then echo 'timingdの起動待ちがタイムアウトしました' >&2; exit 1; fi; \
	    sleep 0.25; \
	  done; \
	  ./bin/gateway -timingd "$(TIMINGD_ADDR)" -listen "$(GATEWAY_ADDR)"

proto:
	PATH="$(shell $(GO) env GOPATH)/bin:$$PATH" $(PROTOC) --go_out=. --go_opt=module=f1-data --go-grpc_out=. --go-grpc_opt=module=f1-data proto/timing.proto

check:
	$(GO) build ./...
	$(GO) vet ./...
