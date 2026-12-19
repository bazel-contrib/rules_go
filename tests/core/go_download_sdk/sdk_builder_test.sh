#!/usr/bin/env bash
set -eu

ln -s "$(type -P true)" "$TEST_TMPDIR/true"
PATH="" GO_BINARY="$TEST_TMPDIR/true" LD_FLAGS="" \
    "$BASH" "$1" pack covdata builder
