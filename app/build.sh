#!/bin/sh
# Builds the server as one static binary. SQLite is a C library, so this needs
# a C compiler and musl: on golang:1.26-alpine, `apk add gcc musl-dev`.
# Usage: build.sh <output>
set -e
cd "$(dirname "$0")"
CGO_ENABLED=1 exec go build -trimpath \
  -tags "netgo osusergo sqlite_omit_load_extension sqlite_stat4" \
  -ldflags "-s -w -linkmode external -extldflags -static" \
  -o "$1" .
