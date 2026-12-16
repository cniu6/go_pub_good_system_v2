#!/bin/sh

# Build hook invoked by `gf docker` before docker build.
# The release binary and runtime config are prepared by build.bat / packrelease.
set -e

if [ ! -f build/hotgo ]; then
  echo "missing build/hotgo; run build.bat first" >&2
  exit 1
fi
