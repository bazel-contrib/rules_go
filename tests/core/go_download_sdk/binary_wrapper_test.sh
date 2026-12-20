#!/usr/bin/env bash
set -eu

# The second check below runs this script as GO_BINARY.
if [[ -n "${EXPECTED_HOME_PARENT:-}" ]]; then
    [[ "${HOME%/*}" == "$EXPECTED_HOME_PARENT" ]] && exit
    echo >&2 "HOME is $HOME, want it in $EXPECTED_HOME_PARENT"
    exit 1
fi

ln -s "$(type -P true)" "$TEST_TMPDIR/true"
PATH="" GO_BINARY="$TEST_TMPDIR/true" LD_FLAGS="" \
    "$BASH" "$1" pack covdata builder

# HOME must sit in the directory of the outputs, because the hermetic
# linux-sandbox keeps the rest of the execroot read-only.
case "$0" in /*) self="$0" ;; *) self="$PWD/$0" ;; esac
wrapper="$PWD/$1"
(cd "$TEST_TMPDIR" && EXPECTED_HOME_PARENT="$PWD/out" GO_BINARY="$self" LD_FLAGS="" \
    "$BASH" "$wrapper" out/pack out/covdata out/builder)
