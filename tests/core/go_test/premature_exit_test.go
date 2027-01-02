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

package premature_exit_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library", "go_test")

go_test(
    name = "os_exit_test",
    srcs = ["os_exit_test.go"],
)

go_test(
    name = "syscall_exit_test",
    srcs = ["syscall_exit_test.go"],
)

go_test(
    name = "test_main_exit_test",
    srcs = ["test_main_exit_test.go"],
)

go_library(
    name = "saved",
    srcs = ["saved.go"],
    importpath = "example.com/saved",
)

go_test(
    name = "helper_test",
    srcs = ["helper_test.go"],
    deps = [":saved"],
)

go_test(
    name = "helper_then_exit_test",
    srcs = ["helper_then_exit_test.go"],
    deps = [":saved"],
)

go_test(
    name = "child_exit_test",
    srcs = ["child_exit_test.go"],
)

go_test(
    name = "init_chdir_test",
    srcs = ["init_chdir_test.go"],
)

go_test(
    name = "profile_error_test",
    srcs = ["profile_error_test.go"],
    # A directory, so that it can't be created.
    args = ["-test.cpuprofile=."],
)

-- os_exit_test.go --
package os_exit

import (
	"os"
	"testing"
)

func TestExit(t *testing.T) {
	os.Exit(0)
}

-- syscall_exit_test.go --
package syscall_exit

import (
	"syscall"
	"testing"
)

func TestExit(t *testing.T) {
	syscall.Exit(0)
}

-- test_main_exit_test.go --
package test_main_exit

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	os.Exit(0)
}

func TestSkipped(t *testing.T) {
	t.Fatal("not reached")
}

-- saved.go --
// Package saved keeps the environment that the process was started with. It is
// initialized before most packages, as it only imports syscall.
package saved

import "syscall"

var Env = syscall.Environ()

-- helper_then_exit_test.go --
package helper_then_exit

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"example.com/saved"
)

func TestExit(t *testing.T) {
	if os.Getenv("HELPER") != "" {
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestExit$")
	cmd.Env = append(saved.Env, "HELPER=1")
	// The result doesn't matter, as this test exits before it can report it.
	_ = cmd.Run()
	syscall.Exit(0)
}

-- helper_test.go --
package helper

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"example.com/saved"
)

// Taken before main, as a test can do to restore the environment later.
var initialEnv = os.Environ()

func TestHelper(t *testing.T) {
	if os.Getenv("EXIT_EARLY") != "" {
		os.Exit(0)
	}
	// On Windows, the test wrapper sets GO_TEST_RUN_FROM_BAZEL for the process
	// that it starts. This does the same on other systems.
	if os.Getenv("START_LIKE_WRAPPER") != "" {
		os.Unsetenv("START_LIKE_WRAPPER")
		runHelper(t, append(os.Environ(), "GO_TEST_RUN_FROM_BAZEL=1"))
	}
}

func runHelper(t *testing.T, env []string) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelper$")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestHelperWithInitialEnvironment(t *testing.T) {
	runHelper(t, initialEnv)
}

// The helper may exit early, as it isn't the test that Bazel started.
func TestHelperWithEnvironmentOfDependency(t *testing.T) {
	runHelper(t, append(saved.Env, "EXIT_EARLY=1"))
}

// A process that Bazel didn't start as a go_test, such as a helper of a test in
// another language, leaves the file to its parent.
func TestHelperOfOtherTest(t *testing.T) {
	file := filepath.Join(t.TempDir(), "premature_exit")
	if err := os.WriteFile(file, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	// Without GO_TEST_WRAP, the helper starts its test wrapper.
	var env []string
	for _, v := range initialEnv {
		if !strings.HasPrefix(v, "GO_TEST_RUN_FROM_BAZEL=") && !strings.HasPrefix(v, "GO_TEST_WRAP=") {
			env = append(env, v)
		}
	}
	// The last value of a variable wins.
	runHelper(t, append(env,
		"TEST_PREMATURE_EXIT_FILE="+file,
		"XML_OUTPUT_FILE="+filepath.Join(t.TempDir(), "test.xml"),
		"START_LIKE_WRAPPER=1",
	))
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the helper removed the file: %v", err)
	}
}

-- init_chdir_test.go --
package init_chdir

import (
	"os"
	"runtime"
	"testing"
)

// Sets up once, although the test wrapper starts the test executable again.
func init() {
	if os.Getenv("SET_UP") != "" {
		return
	}
	if err := os.Chdir(os.Getenv("TEST_TMPDIR")); err != nil {
		panic(err)
	}
	if err := os.WriteFile("fixture.txt", nil, 0o666); err != nil {
		panic(err)
	}
	os.Setenv("SET_UP", "1")
}

func TestFixture(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the test wrapper doesn't keep the working directory")
	}
	if _, err := os.Stat("fixture.txt"); err != nil {
		t.Fatal(err)
	}
}

-- profile_error_test.go --
package profile_error

import "testing"

func TestPass(t *testing.T) {}

-- child_exit_test.go --
package child_exit

import (
	"os"
	"os/exec"
	"testing"
)

func TestChild(t *testing.T) {
	if os.Getenv("CHILD") != "" {
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestChild$")
	cmd.Env = append(os.Environ(), "CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
`,
	})
}

func TestExitFromTestFails(t *testing.T) {
	targets := []string{"//:os_exit_test"}
	if bazel_testing.BazelMajorVersion() >= 8 {
		// Bazel 7 doesn't check TEST_PREMATURE_EXIT_FILE.
		targets = append(targets, "//:syscall_exit_test", "//:helper_then_exit_test")
	}
	for _, target := range targets {
		t.Run(target, func(t *testing.T) {
			err := bazel_testing.RunBazel("test", target)
			if err == nil {
				t.Fatal("expected bazel test to have failed")
			}
			if xerr, ok := err.(*bazel_testing.StderrExitError); !ok || xerr.Err.ExitCode() != 3 {
				t.Fatalf("expected bazel test to fail with exit code 3 (TESTS_FAILED), got: %s", err)
			}
		})
	}
}

func TestOtherExitsPass(t *testing.T) {
	if err := bazel_testing.RunBazel("test", "//:test_main_exit_test", "//:child_exit_test", "//:helper_test"); err != nil {
		t.Fatal(err)
	}
}

func TestInitKeepsDirectory(t *testing.T) {
	if err := bazel_testing.RunBazel("test", "//:init_chdir_test"); err != nil {
		t.Fatal(err)
	}
}

// testing.M.Run doesn't create the file if it can't start a profile.
func TestProfileErrorPasses(t *testing.T) {
	if err := bazel_testing.RunBazel("test", "//:profile_error_test"); err != nil {
		t.Fatal(err)
	}
}
