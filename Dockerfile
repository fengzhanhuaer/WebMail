# ============================================
# Stage 1: Build React + Vite Frontend (native on build host for fast multi-arch)
# ============================================
FROM --platform=$BUILDPLATFORM node:22-alpine AS web-builder
WORKDIR /src/web

COPY web/package.json web/package-lock.json* ./
RUN npm ci || npm install

COPY web/ ./
RUN npm run build

# ============================================
# Stage 2: Cross-compile Single Static Go Binary
# ============================================
FROM --platform=$BUILDPLATFORM golang:1.24-alpine AS go-builder
WORKDIR /src

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_TIME=unknown

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=web-builder /src/web/dist ./web/dist

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X webmail/internal/version.Version=${VERSION} -X webmail/internal/version.Commit=${COMMIT} -X webmail/internal/version.BuildTime=${BUILD_TIME}" \
    -o /out/webmail ./cmd/webmail

# ============================================
# Stage 3: Minimal Runtime Image (~25MB)
# ============================================
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata su-exec && \
    addgroup -g 10001 webmail && \
    adduser -D -u 10001 -G webmail webmail && \
    mkdir -p /data/bin && chown -R webmail:webmail /data

WORKDIR /app
COPY --from=go-builder /out/webmail /app/webmail
COPY docker-entrypoint.sh /usr/local/bin/docker-entrypoint.sh
RUN sed -i 's/\r$//' /usr/local/bin/docker-entrypoint.sh && \
    chmod +x /usr/local/bin/docker-entrypoint.sh

ENV PORT=8080 \
    DATA_DIR=/data \
    PUID=10001 \
    PGID=10001 \
    AUTH_USERNAME=admin \
    AUTH_PASSWORD=admin123 \
    MAX_MAIL_DB_MB=2048 \
    SYNC_INTERVAL_SECONDS=180

EXPOSE 8080
VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/api/health || exit 1

ENTRYPOINT ["/usr/local/bin/docker-entrypoint.sh"]
