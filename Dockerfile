FROM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS builder

ARG VERSION=dev
ENV GOTOOLCHAIN=local GOWORK=off GOFLAGS= GOEXPERIMENT= CGO_ENABLED=0 GOAMD64=v1 GOARM64=v8.0

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go run ./cmd/notices -check -verify
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o asura ./cmd/asura

FROM alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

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
