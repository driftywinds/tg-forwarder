FROM golang:1.25-alpine AS builder

# modernc.org/sqlite is pure Go — no cgo, no gcc needed.
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o filestore-bot .

# ── Runtime image ─────────────────────────────────────────────────────────────
FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
 && addgroup -S app -g 1000 \
 && adduser -S -G app -u 1000 app

WORKDIR /app
COPY --from=builder /app/filestore-bot ./filestore-bot

# Persist the database across restarts. The directory is owned by the
# unprivileged runtime user; when binding a host directory instead of a named
# volume, make it writable by UID 1000 (see README).
RUN mkdir -p /app/data && chown -R app:app /app
VOLUME ["/app/data"]
ENV DB_PATH=/app/data/filestore.db

USER app
CMD ["./filestore-bot"]
