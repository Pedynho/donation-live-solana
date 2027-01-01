# syntax=docker/dockerfile:1
# Pinned versions; make build / make up pull the newest build of each (--pull).
FROM golang:1.27.5-alpine3.25 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ ./cmd/...

FROM alpine:3.25
# alpine already ships CA certificates and busybox wget (used by the healthcheck)
RUN adduser -D -u 10001 app && mkdir -p /data/audio && chown app /data/audio
COPY --from=build /out/ /usr/local/bin/
USER app
ENV AUDIO_DIR=/data/audio HTTP_ADDR=:8080
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=3s --retries=20 CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["donations"]
