#!/bin/sh
# Builds the Windows program and its licence files into dist/.
set -eu
cd "$(dirname "$0")"
mkdir -p dist
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H windowsgui" -o dist/OpenHVACService.exe .
