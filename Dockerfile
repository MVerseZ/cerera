# Этап сборки
FROM golang:alpine AS builder

RUN apk add --no-cache git make gcc musl-dev
ENV GOTOOLCHAIN=auto
WORKDIR /app

COPY go.mod go.sum ./
COPY . .

RUN go build -v ./...
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /app/cerera ./cmd/cerera
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /app/cereractl ./cmd/cereractl

# Этап запуска
FROM alpine:latest

RUN apk add --no-cache ca-certificates \
    && addgroup -S cerera \
    && adduser -S -G cerera -h /app cerera

COPY --from=builder /app/cerera /usr/local/bin/cerera
COPY --from=builder /app/cereractl /usr/local/bin/cereractl

WORKDIR /app
RUN mkdir -p /app/data /app/config && chown -R cerera:cerera /app

USER cerera
EXPOSE 1337 31100

CMD ["cerera", "--mode=p2p", "--http=1337", "--port=31100", "--data-dir=/app/data", "--miner"]
