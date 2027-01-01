FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS builder

ARG VERSION=dev
ENV GOTOOLCHAIN=local GOWORK=off GOFLAGS= GOEXPERIMENT= CGO_ENABLED=0 GOAMD64=v1 GOARM64=v8.0

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go run ./cmd/notices -check -verify
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o asura ./cmd/asura

FROM alpine:3.25@sha256:deacde40308b959536d03736c06b3d40e090189155a25fe244ec5c606cf9dc2e

RUN apk add --no-cache ca-certificates tzdata && \
    adduser -D -H -s /sbin/nologin asura && \
    mkdir -p /app/data && chown asura:asura /app/data

WORKDIR /app
COPY --from=builder /build/asura .
COPY --from=builder /build/LICENSE /build/THIRD_PARTY_NOTICES.txt /usr/share/licenses/asura/

USER asura

EXPOSE 8090

ENTRYPOINT ["./asura"]
CMD ["-config", "/app/config.yaml"]
