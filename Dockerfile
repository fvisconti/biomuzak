# Build stage (must satisfy the go directive in go.mod)
FROM golang:1.25-alpine AS builder

WORKDIR /app

# Copy go mod files
COPY go.mod go.sum ./

# Download dependencies
RUN go mod download

# Copy source code
COPY . .

# Build the application
RUN CGO_ENABLED=0 GOOS=linux go build -a -installsuffix cgo -o server ./cmd/server

# Production stage
FROM alpine:latest

WORKDIR /root/

# Copy the binary from builder
COPY --from=builder /app/server .

# Copy database migrations
COPY --from=builder /app/db /root/db

# Create upload directory
RUN mkdir -p /root/uploads

# Expose port
EXPOSE 8080

# Run the application
CMD ["./server"]
