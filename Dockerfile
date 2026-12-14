# Multi-stage build for orbit-server daemon
FROM golang:1.27.5-alpine AS builder

WORKDIR /src

# Install build prerequisites
RUN apk add --no-cache git ca-certificates

# Cache Go modules
COPY go.mod go.sum ./
RUN go mod download

# Build standalone orbit-server binary
ARG VERSION=dev
ARG COMMIT=none
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT}" -o /bin/orbit-server ./cmd/orbit-server

# Minimal runtime image
FROM alpine:3.25

RUN apk add --no-cache ca-certificates tzdata wget \
  && addgroup -S orbit \
  && adduser -S -G orbit orbit \
  && mkdir -p /app /data \
  && chown orbit:orbit /app /data \
  && chmod 0700 /data

WORKDIR /app

COPY --from=builder /bin/orbit-server /usr/local/bin/orbit-server

USER orbit:orbit

EXPOSE 10015

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget --no-verbose --tries=1 --spider http://127.0.0.1:10015/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/orbit-server"]
