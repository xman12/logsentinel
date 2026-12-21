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

# Stage 3: Runtime image with git and Node.js/npx.
# Codex CLI and Cursor CLI are optional: if their download hosts are blocked,
# the image still builds and LogSentinel runs with API/local LLM profiles.
FROM node:22-bookworm-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
      git ca-certificates tzdata openssh-client curl bsdutils \
    && rm -rf /var/lib/apt/lists/* \
    && userdel -r node \
    && useradd -m -u 1000 -s /bin/sh logsentinel \
    && mkdir -p /data /app \
    && chown -R logsentinel:logsentinel /data /app

# Optional Codex CLI. A blocked npm registry must not fail the image build.
RUN if npm install -g @openai/codex --no-fund --no-audit --fetch-retries=1 --fetch-timeout=20000; then \
      npm cache clean --force; \
      codex --version; \
    else \
      echo "warning: Codex CLI not installed; Codex profiles will be unavailable"; \
      npm cache clean --force || true; \
    fi

WORKDIR /app
COPY --from=go-builder /out/logsentinel /app/logsentinel

USER logsentinel

# Optional Cursor CLI (`agent`) into /home/logsentinel/.local/bin.
# A blocked cursor.com must not fail the image build.
RUN if curl -fsSL --connect-timeout 10 --max-time 90 https://cursor.com/install -o /tmp/cursor-install.sh; then \
      if bash /tmp/cursor-install.sh && test -x /home/logsentinel/.local/bin/agent; then \
        /home/logsentinel/.local/bin/agent --version; \
      else \
        echo "warning: Cursor CLI installer failed; Cursor profiles will be unavailable"; \
      fi; \
    else \
      echo "warning: Cursor CLI not installed; cursor.com is unreachable"; \
    fi; \
    rm -f /tmp/cursor-install.sh

ENV PATH="/home/logsentinel/.local/bin:${PATH}" \
    LOGSENTINEL_ADDR=:8080 \
    LOGSENTINEL_DATA_DIR=/data \
    LOGSENTINEL_LOG_LEVEL=info

# Report CLI availability without failing the build when a binary is missing.
RUN echo "CLI availability:" \
    && (command -v codex >/dev/null && codex --version || echo "codex: not installed") \
    && (command -v agent >/dev/null && agent --version || echo "agent: not installed")

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
    CMD curl -fsS http://127.0.0.1:8080/api/health >/dev/null 2>&1 || exit 1

ENTRYPOINT ["/app/logsentinel"]
