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

# Stage 3: Runtime image with git, Node.js/npx, Codex CLI, and Cursor CLI
FROM node:22-bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
      git ca-certificates tzdata openssh-client curl bsdutils \
    && rm -rf /var/lib/apt/lists/* \
    && npm install -g @openai/codex \
    && npm cache clean --force \
    && userdel -r node \
    && useradd -m -u 1000 -s /bin/sh logsentinel \
    && mkdir -p /data /app \
    && chown -R logsentinel:logsentinel /data /app

WORKDIR /app
COPY --from=go-builder /out/logsentinel /app/logsentinel

USER logsentinel

# Install Cursor CLI (`agent`) into /home/logsentinel/.local/bin
RUN curl -fsSL https://cursor.com/install | bash \
    && test -x /home/logsentinel/.local/bin/agent

ENV PATH="/home/logsentinel/.local/bin:${PATH}" \
    LOGSENTINEL_ADDR=:8080 \
    LOGSENTINEL_DATA_DIR=/data \
    LOGSENTINEL_LOG_LEVEL=info

# Verify both CLIs are discoverable at build time
RUN agent --version && codex --version

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/api/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/logsentinel"]
