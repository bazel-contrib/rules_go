package wasm_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

func TestWasm(t *testing.T) {
	for _, rlocationpath := range strings.Fields(os.Getenv("WASM_BINARIES")) {
		path, err := runfiles.Rlocation(rlocationpath)
		if err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(content, []byte("\x00asm")) {
			t.Errorf("%s is not a WebAssembly module", rlocationpath)
		}
	}
}
