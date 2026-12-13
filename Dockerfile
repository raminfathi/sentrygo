# Stage 1: Build Go binary
FROM golang:1.22-alpine AS builder
WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -o sentrygo ./cmd/api/main.go

# Stage 2: Minimal runtime image
FROM alpine:latest
RUN apk add --no-cache ffmpeg tzdata ca-certificates iputils iproute2

WORKDIR /app
COPY --from=builder /app/sentrygo .
COPY --from=builder /app/templates ./templates
COPY --from=builder /app/cascade ./cascade
RUN mkdir -p /app/archive /app/data /app/assets /app/snapshots

EXPOSE 8080
CMD ["./sentrygo"]