FROM oven/bun:1.3.10@sha256:b86c67b531d87b4db11470d9b2bd0c519b1976eee6fcd71634e73abfa6230d2e AS builder

WORKDIR /build
COPY web/package.json .
COPY web/bun.lock .
RUN bun install --frozen-lockfile
COPY ./web .
COPY ./VERSION .
# Run Vite directly with Bun's low-memory GC mode. The image's node executable
# points to Bun, so Node/V8 heap flags do not constrain this build.
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat VERSION) bun --smol ./node_modules/vite/bin/vite.js build

FROM golang:1.26.12-alpine@sha256:e48d0fb2a2d1aa6959b08cc4424ac6ec0f166af3812b6beec13b56dfc401c674 AS builder2
ENV GO111MODULE=on CGO_ENABLED=0

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=builder /build/dist ./web/dist
RUN go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api

FROM debian:bookworm-slim@sha256:7b140f374b289a7c2befc338f42ebe6441b7ea838a042bbd5acbfca6ec875818

COPY deploy/security/libpcre2-8-0_10.42-1+deb12u2_amd64.deb /tmp/libpcre2-8-0.deb
# Advance this date when Debian publishes security fixes so the shared build
# cache cannot retain an older apt upgrade layer across production releases.
ARG OPENCODEX_DEBIAN_SECURITY_REFRESH=2026-12-21
RUN test -n "$OPENCODEX_DEBIAN_SECURITY_REFRESH" \
    && apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget login passwd \
    && echo 'd2f7edfcc7689b9e0761c2742cc824ac86a20768bc5e8057818dc6875291fe76  /tmp/libpcre2-8-0.deb' | sha256sum -c - \
    && dpkg -i /tmp/libpcre2-8-0.deb \
    && rm -f /tmp/libpcre2-8-0.deb \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates \
    && groupadd --gid 1001 newapi \
    && useradd --uid 1001 --gid 1001 --no-create-home --home-dir /data --shell /usr/sbin/nologin newapi \
    && mkdir -p /data \
    && chown 1001:1001 /data

COPY --from=builder2 /build/new-api /
EXPOSE 3000
WORKDIR /data
USER 1001:1001
ENTRYPOINT ["/new-api"]
