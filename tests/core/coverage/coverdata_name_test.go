// Copyright 2026 The Bazel Authors. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package coverdata_name_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")

go_library(
    name = "coverdata",
    srcs = ["coverdata.go"],
    importpath = "example.com/coverdata",
)

go_library(
    name = "imports",
    srcs = ["imports.go"],
    importpath = "example.com/imports",
    deps = [":coverdata"],
)

go_library(
    name = "declares",
    srcs = [
        "declares.go",
        "other.go",
    ],
    importpath = "example.com/declares",
)
-- coverdata.go --
package coverdata

func F() int { return 12 }
-- imports.go --
package imports

import "example.com/coverdata"

func F() int { return coverdata.F() }
-- declares.go --
package declares

func coverdata() int { return 34 }
-- other.go --
package declares

func F() int { return coverdata() }
`,
	})
}

func Test(t *testing.T) {
	for _, target := range []string{"//:imports", "//:declares"} {
		t.Run(target, func(t *testing.T) {
			if err := bazel_testing.RunBazel(
				"build",
				"--collect_code_coverage",
				"--instrumentation_filter=.*",
				target,
			); err != nil {
				t.Fatal(err)
			}
		})
	}
}
