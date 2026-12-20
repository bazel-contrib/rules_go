#!/usr/bin/env bash
set -eu

ln -s "$(type -P true)" "$TEST_TMPDIR/true"
PATH="" GO_BINARY="$TEST_TMPDIR/true" LD_FLAGS="" \
    "$BASH" "$1" pack covdata builder

# The wrapper must write only to the directory of its outputs, because the
# hermetic linux-sandbox keeps the rest of the execroot read-only. Root ignores
# the read-only mode, so this check needs another user.
if [[ "$EUID" != 0 ]]; then
    wrapper="$PWD/$1"
    execroot="$TEST_TMPDIR/execroot"
    mkdir -p "$execroot/out"
    # Stands in for `go build`, which creates the cache under HOME.
    cat > "$TEST_TMPDIR/fake_go" <<EOF
#!$BASH
[[ "\$1" == clean ]] || $(type -P mkdir) -p "\$HOME"
EOF
    chmod +x "$TEST_TMPDIR/fake_go"
    chmod a-w "$execroot"
    (cd "$execroot" && PATH="" GO_BINARY="$TEST_TMPDIR/fake_go" LD_FLAGS="" \
        "$BASH" "$wrapper" out/pack out/covdata out/builder)
    chmod u+w "$execroot"
fi
