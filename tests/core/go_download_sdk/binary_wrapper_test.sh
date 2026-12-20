#!/usr/bin/env bash
set -eu

# The second check below runs this script as GO_BINARY.
if [[ -n "${EXPECTED_HOME:-}" ]]; then
    if [[ "$HOME" != "$EXPECTED_HOME" ]]; then
        echo >&2 "HOME is $HOME, want $EXPECTED_HOME"
        exit 1
    fi
    if [[ "$1" == build ]]; then
        : > "$GO_BINARY_RAN"
    fi
    exit
fi

# The wrapper must run without coreutils on Linux. On macOS it resolves
# GO_BINARY with readlink, so this check does not apply there.
if [[ "$OSTYPE" != darwin* ]]; then
    ln -s "$(type -P true)" "$TEST_TMPDIR/true"
    PATH="" GO_BINARY="$TEST_TMPDIR/true" LD_FLAGS="" \
        "$BASH" "$1" out/pack out/covdata out/builder
fi

# HOME must sit in the directory of the outputs, because the hermetic
# linux-sandbox keeps the rest of the execroot read-only.
case "$0" in /*) self="$0" ;; *) self="$PWD/$0" ;; esac
wrapper="$PWD/$1"
(cd "$TEST_TMPDIR" &&
    EXPECTED_HOME="$PWD/out/_go_tool_binary-fake-home-pack" \
    GO_BINARY_RAN="$PWD/go_binary_ran" GO_BINARY="$self" LD_FLAGS="" \
    "$BASH" "$wrapper" out/pack out/covdata out/builder)
if [[ ! -e "$TEST_TMPDIR/go_binary_ran" ]]; then
    echo >&2 "the wrapper did not run GO_BINARY build"
    exit 1
fi
