# Stage 1: Build the Go gateway binary
FROM golang:1.22-alpine AS builder

WORKDIR /app

# Copy dependency manifests and download Go modules
COPY go.mod go.sum ./
RUN go mod download

# Copy application source code
COPY cmd/ ./cmd/
COPY pkg/ ./pkg/

# Compile the Go application statically
RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-w -s" -o /app/gateway ./cmd/gateway/main.go

# Stage 2: Minimal runtime image
FROM alpine:3.19

# Add CA certificates and curl for health checking/diagnostics
RUN apk --no-cache add ca-certificates curl

WORKDIR /app
COPY --from=builder /app/gateway /app/gateway

EXPOSE 8000

# Run the compiled binary
CMD ["/app/gateway"]
