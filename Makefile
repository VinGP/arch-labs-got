.DEFAULT_GOAL := verify
BIN ?= $(CURDIR)/bin
GO ?= go
export GOBIN := $(BIN)
export GIN_MODE := release
ifeq ($(OS),Windows_NT)
EXE := .exe
endif

.PHONY: verify tools test race test-docker lint lint-docker format build run run-facade run-controller up down up-local down-local generate generate-docker proto mocks swag load-test scaling-test

verify: lint test
tools: $(BIN)/gotestsum$(EXE) $(BIN)/golangci-lint$(EXE) $(BIN)/mockgen$(EXE) $(BIN)/swag$(EXE) $(BIN)/goimports$(EXE) $(BIN)/protoc-gen-go$(EXE) $(BIN)/protoc-gen-go-grpc$(EXE)

$(BIN)/gotestsum$(EXE):
	$(GO) install gotest.tools/gotestsum@v1.13.0
$(BIN)/golangci-lint$(EXE):
	$(GO) install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0
$(BIN)/mockgen$(EXE):
	$(GO) install go.uber.org/mock/mockgen@v0.6.0
$(BIN)/swag$(EXE):
	$(GO) install github.com/swaggo/swag/cmd/swag@v1.16.6
$(BIN)/goimports$(EXE):
	$(GO) install golang.org/x/tools/cmd/goimports@v0.53.0
$(BIN)/protoc-gen-go$(EXE):
	$(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
$(BIN)/protoc-gen-go-grpc$(EXE):
	$(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

test: $(BIN)/gotestsum$(EXE)
	$(BIN)/gotestsum$(EXE) --format testdox -- -race -count=1 ./...
race: test
test-docker:
	docker compose --profile test run --build --rm tests
lint: $(BIN)/golangci-lint$(EXE)
	$(BIN)/golangci-lint$(EXE) run --config .golangci.yml ./...
lint-docker:
	docker compose --profile tools run --build --rm lint
format: $(BIN)/goimports$(EXE)
	$(BIN)/goimports$(EXE) -local arch-labs -w cmd config internal pkg test
build:
	$(GO) build -trimpath -o bin/facade$(EXE) ./cmd/facade
	$(GO) build -trimpath -o bin/controller$(EXE) ./cmd/controller
run run-facade:
	$(GO) run ./cmd/facade
run-controller:
	$(GO) run ./cmd/controller
up:
	docker compose up --build -d gateway
down:
	docker compose down
up-local:
	pwsh -NoProfile -File deploy/local.ps1 up
down-local:
	pwsh -NoProfile -File deploy/local.ps1 down
generate: proto mocks swag
generate-docker:
	docker compose --profile tools run --build --rm generate
proto: $(BIN)/protoc-gen-go$(EXE) $(BIN)/protoc-gen-go-grpc$(EXE)
	protoc -I api/proto --plugin=protoc-gen-go=$(BIN)/protoc-gen-go$(EXE) --plugin=protoc-gen-go-grpc=$(BIN)/protoc-gen-go-grpc$(EXE) --go_out=. --go_opt=module=arch-labs --go-grpc_out=. --go-grpc_opt=module=arch-labs api/proto/chat_controller.proto
mocks: $(BIN)/mockgen$(EXE)
	$(BIN)/mockgen$(EXE) -source=pkg/chat/types.go -destination=test/mocks/controller.go -package=mocks Controller
	$(BIN)/mockgen$(EXE) -source=internal/controller/repository/store.go -destination=test/mocks/store.go -package=mocks Store
swag: $(BIN)/swag$(EXE)
	$(BIN)/swag$(EXE) init --parseInternal -g cmd/facade/main.go -o docs/swagger
load-test scaling-test: $(BIN)/gotestsum$(EXE)
	$(BIN)/gotestsum$(EXE) --format standard-verbose -- ./test/integration -run '^$$' -bench BenchmarkScaling -benchtime=1x -count=3
