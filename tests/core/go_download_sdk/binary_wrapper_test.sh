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

case "$0" in /*) self="$0" ;; *) self="$PWD/$0" ;; esac
wrapper="$PWD/$1"
cd "$TEST_TMPDIR"

# The wrapper must run without coreutils on Linux. On macOS it resolves
# GO_BINARY with readlink, so this check does not apply there.
if [[ "$OSTYPE" != darwin* ]]; then
    ln -s "$(type -P true)" true
    PATH="" GO_BINARY="$PWD/true" LD_FLAGS="" \
        "$BASH" "$wrapper" out/pack out/covdata out/builder
fi

# HOME must sit in the directory of the outputs, because the hermetic
# linux-sandbox keeps the rest of the execroot read-only. The name of
# GO_BINARY holds characters that the shell parses, so this also checks
# that the wrapper quotes it.
ln -s "$self" "go (symlink)"
EXPECTED_HOME="$PWD/out/_go_tool_binary-fake-home-pack" \
    GO_BINARY_RAN="$PWD/go_binary_ran" GO_BINARY="./go (symlink)" LD_FLAGS="" \
    "$BASH" "$wrapper" out/pack out/covdata out/builder
if [[ ! -e go_binary_ran ]]; then
    echo >&2 "the wrapper did not run GO_BINARY build"
    exit 1
fi
