//go:build go1.23

/* Copyright 2026 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package ldflags_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

func TestToolchainLdflagsNotRecorded(t *testing.T) {
	stdlibPkgDir, err := runfiles.Rlocation("_main/stdlib_/pkg")
	if err != nil {
		t.Fatal(err)
	}

	foundCgo := false
	err = filepath.WalkDir(stdlibPkgDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".a" {
			return err
		}
		archive, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if d.Name() == "cgo.a" {
			foundCgo = true
		}
		// Set by force_rebuild_transition in stdlib_files.bzl.
		if bytes.Contains(archive, []byte("stdlib_test_linkopt")) {
			t.Errorf("%s records the linker flags of the C toolchain", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !foundCgo {
		t.Error("could not locate cgo.a")
	}
}
