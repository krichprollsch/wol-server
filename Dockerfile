# Stage 1: Build
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache git
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .

# Generate templ code, build main binary, build migrate binary
RUN go run github.com/a-h/templ/cmd/templ@v0.3.1020 generate && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o /wol-server ./cmd/server && \
    CGO_ENABLED=0 go build -ldflags="-s -w" -o /wol-migrate ./cmd/migrate

# Stage 2: Runtime
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget
COPY --from=builder /wol-server /usr/local/bin/wol-server
COPY --from=builder /wol-migrate /usr/local/bin/wol-migrate
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- "http://localhost:${SRV_PORT:-8080}/api/health" || exit 1
ENTRYPOINT ["wol-server"]
