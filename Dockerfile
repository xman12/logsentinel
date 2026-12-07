# Stage 1: Build React SPA frontend
FROM node:22-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci
COPY web/ ./
RUN npm run build

# Stage 2: Build Go backend with embedded frontend
FROM golang:1.26-alpine AS go-builder
WORKDIR /src
ENV GO111MODULE=on \
    CGO_ENABLED=0 \
    GOTOOLCHAIN=auto

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/embed.go ./web/embed.go
COPY --from=web-builder /src/web/dist ./web/dist

RUN go build -trimpath -ldflags="-s -w" -o /out/logsentinel ./cmd/server

# Stage 3: Minimal runtime image with git + CA certs
FROM alpine:3.21
RUN apk add --no-cache git ca-certificates tzdata openssh-client \
    && adduser -D -u 1000 logsentinel \
    && mkdir -p /data \
    && chown -R logsentinel:logsentinel /data

WORKDIR /app
COPY --from=go-builder /out/logsentinel /app/logsentinel

USER logsentinel

ENV LOGSENTINEL_ADDR=:8080 \
    LOGSENTINEL_DATA_DIR=/data \
    LOGSENTINEL_LOG_LEVEL=info

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/api/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/logsentinel"]
