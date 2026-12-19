#!/usr/bin/env bash

set -eu

GO_BINARY="$1"
shift
# The first argument is an output in the SDK command directory. When
# building the rules_go builder, it is followed by the builder sources.
out="$1"

# An absolute, output-specific HOME gives concurrent builds separate Go caches.
export HOME="${PWD}/_sdk_builder_home/$out"
export GOCACHE="$HOME/cache" GOPATH="$HOME/gopath"
trap '"$GO_BINARY" clean -cache' EXIT

# Resolve GO_BINARY to the real SDK so that `go` derives GOROOT from the
# extracted repository rather than from sandbox symlinks. Linux already does
# this implicitly (os.Executable reads /proc/self/exe), but macOS uses the
# unresolved path, and go:embed rejects symlinked files ("cannot embed
# irregular file"), e.g. in SDKs that embed files into cmd/pack's deps.
while [[ "${OSTYPE}" == darwin* && -L "${GO_BINARY}" ]]; do
  link="$(readlink "${GO_BINARY}")"
  case "${link}" in
    /*) GO_BINARY="${link}" ;;
    *) GO_BINARY="$(dirname "${GO_BINARY}")/${link}" ;;
  esac
done

read -r -a packages <<< "$SDK_PACKAGES"
GO111MODULE=on "$GO_BINARY" build -C "${out%/*}" -o ./ "${packages[@]}"
if (( $# > 1 )); then
  "$GO_BINARY" build -o "$@"
fi
