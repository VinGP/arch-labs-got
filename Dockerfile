FROM golang:1.26-bookworm AS source
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV GIN_MODE=release

FROM source AS build
RUN CGO_ENABLED=1 go build -trimpath -o /out/facade ./cmd/facade && \
    CGO_ENABLED=1 go build -trimpath -o /out/controller ./cmd/controller

FROM source AS tooling
ENV GOBIN=/usr/local/bin
RUN apt-get update && apt-get install -y --no-install-recommends protobuf-compiler && rm -rf /var/lib/apt/lists/*
RUN go install gotest.tools/gotestsum@v1.13.0 && \
    go install go.uber.org/mock/mockgen@v0.6.0 && \
    go install github.com/swaggo/swag/cmd/swag@v1.16.6 && \
    go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12 && \
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1 && \
    go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0

FROM tooling AS tests
CMD ["gotestsum", "--format", "testdox", "--", "-race", "-count=1", "./..."]

FROM debian:bookworm-slim AS runtime
RUN useradd --system --uid 10001 chat && mkdir -p /app/data && chown -R chat:chat /app
WORKDIR /app
USER chat

FROM runtime AS facade
COPY --from=build /out/facade /usr/local/bin/facade
ENTRYPOINT ["facade"]

FROM runtime AS controller
COPY --from=build /out/controller /usr/local/bin/controller
ENTRYPOINT ["controller"]

FROM nginx:1.28-alpine AS gateway
RUN apk add --no-cache openssl && mkdir -p /etc/nginx/tls
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY deploy/gateway.sh /gateway.sh
RUN sed -i 's/\r$//' /gateway.sh
ENTRYPOINT ["sh", "/gateway.sh"]
