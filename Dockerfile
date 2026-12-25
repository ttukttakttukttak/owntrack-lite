# Stage 1: Build React + Vite frontend
# Node.js 24.24.0 (2026-12-09 보안 릴리스 17건 패치 적용)
FROM --platform=$BUILDPLATFORM node:24.24.0-alpine3.25 AS web-builder
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm ci || npm install
COPY web/ ./
RUN npm run build

# Stage 2: Build pure-Go static binary (zero CGO, multi-arch cross-compile)
# Go 1.27.5 (2026-12-08 보안 패치 버전)
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.25 AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web_embed.go ./
COPY --from=web-builder /src/web/dist ./web/dist
ARG TARGETOS
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags="-s -w" -o /out/owntrack-lite ./cmd/owntrack-lite

# Stage 3: Minimal hardened runtime with automatic non-root privilege drop (su-exec)
# Alpine Linux 3.25.1 최신 안정 패치 버전
FROM alpine:3.25.1
RUN apk upgrade --no-cache \
 && apk add --no-cache ca-certificates tzdata su-exec \
 && adduser -D -u 10001 -H -s /sbin/nologin appuser \
 && mkdir -p /data \
 && chown 10001:10001 /data

WORKDIR /app
COPY --from=go-builder /out/owntrack-lite /app/owntrack-lite
COPY docker-entrypoint.sh /app/docker-entrypoint.sh
RUN sed -i 's/\r$//' /app/docker-entrypoint.sh && chmod 755 /app/docker-entrypoint.sh

VOLUME ["/data"]
ENV LISTEN_ADDR=":8080" \
    DB_PATH="/data/owntrack.db" \
    TZ="Asia/Seoul"
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=5s --retries=3 \
  CMD ["/app/owntrack-lite", "healthcheck"]
ENTRYPOINT ["/app/docker-entrypoint.sh"]
