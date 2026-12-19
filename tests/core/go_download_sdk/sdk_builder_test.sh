#!/usr/bin/env bash
set -eu

ln -s "$(type -P true)" "$TEST_TMPDIR/true"
PATH="" SDK_PACKAGES="cmd/pack cmd/covdata" \
    "$BASH" "$1" "$TEST_TMPDIR/true" "$TEST_TMPDIR/builder" builder.go
