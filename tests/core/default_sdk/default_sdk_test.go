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

package default_sdk_test

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

func TestDefaultSDKMatchesGoMod(t *testing.T) {
	path, err := runfiles.Rlocation(os.Getenv("GO_MOD"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// go mod tidy drops the toolchain directive once it is not newer than the
	// go directive, in which case the go directive names the SDK version.
	toolchain, goVersion := "", ""
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "toolchain":
			toolchain = fields[1]
		case "go":
			goVersion = "go" + fields[1]
		}
	}
	want := toolchain
	if want == "" {
		want = goVersion
	}
	if want == "" {
		t.Fatalf("%s has neither a toolchain nor a go directive", path)
	}
	if got := runtime.Version(); got != want {
		t.Errorf("the default Go SDK is %s, but go.mod names %s; update go_sdk.download(name = \"go_default_sdk\") in MODULE.bazel", got, want)
	}
}
