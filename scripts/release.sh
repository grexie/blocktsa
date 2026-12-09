#!/bin/sh
set -eu
version=${1:?supply release version}
out=${2:-dist}
mkdir -p "$out"
for os in linux darwin windows; do
  for arch in amd64 arm64; do
    name="blocktsa-$os-$arch"
    if [ "$os" = windows ]; then name="$name.exe"; fi
    CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -mod=readonly -trimpath -buildvcs=false \
      -ldflags="-s -w -buildid= -X main.version=$version" -o "$out/$name" .
  done
done
(cd "$out" && shasum -a 256 blocktsa-* > SHA256SUMS && shasum -a 512 blocktsa-* > SHA512SUMS)
