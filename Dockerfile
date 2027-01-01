# syntax=docker/dockerfile:1.7

# GO_VERSION mirrors the `go` directive in go.mod. CI workflows override this
# from go.mod via scripts/go-version.sh; the default below is the fallback for
# `docker build .` invocations that don't pass --build-arg, and a lint guard
# in ci.yml checks that the two stay in sync.
ARG GO_VERSION=1.26.12

FROM golang:${GO_VERSION}-alpine AS builder

ARG VERSION=dev
ARG COMMIT=unknown
ARG DATE=unknown

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build \
    -ldflags "-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${DATE}" \
    -o /spolia ./cmd/spolia/

FROM alpine:3.24
RUN apk add --no-cache ca-certificates \
    && mkdir -p /config /state && chmod 1777 /config /state
COPY --from=builder /spolia /usr/local/bin/spolia
# The publish workflow generates the second file; a build without it passes too.
COPY LICENSE THIRD_PARTY_LICENSES.tx[t] /usr/share/doc/spolia/
# Config in /config/spolia/, the state (what --new remembers) in /state/spolia/.
ENV XDG_CONFIG_HOME=/config XDG_DATA_HOME=/state
ENTRYPOINT ["spolia"]
