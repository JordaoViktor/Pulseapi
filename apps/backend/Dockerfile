# syntax=docker/dockerfile:1.7
FROM golang:1.26.12-alpine AS build
WORKDIR /src
RUN apk add --no-cache ca-certificates
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ENV CGO_ENABLED=0
RUN mkdir -p /out && \
    go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api && \
    go build -trimpath -ldflags="-s -w" -o /out/worker ./cmd/worker && \
    go build -trimpath -ldflags="-s -w" -o /out/migrate ./cmd/migrate && \
    go build -trimpath -ldflags="-s -w" -o /out/demo-targets ./cmd/demo-targets

FROM alpine:3.25.1 AS runtime
RUN apk add --no-cache ca-certificates tzdata wget && \
    addgroup -g 65532 -S pulseapi && adduser -u 65532 -S -G pulseapi pulseapi
WORKDIR /app
COPY --from=build /out/ /app/
USER 65532:65532
EXPOSE 8080 9091
ENTRYPOINT []
CMD ["/app/api"]
