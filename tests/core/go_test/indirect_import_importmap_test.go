package indirect_import_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/tests/core/go_test/indirect_import"
	"github.com/bazelbuild/rules_go/tests/core/go_test/indirect_import_dep"
)

func TestImportmap(t *testing.T) {
	indirect_import.X = "set by test"
	got := indirect_import_dep.GetX()
	want := "not set"
	if got != want {
		t.Errorf("got %q; want %q", got, want)
	}
}
