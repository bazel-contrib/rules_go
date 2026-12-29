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

// Package prematureexit takes TEST_PREMATURE_EXIT_FILE out of the environment,
// so that no process that a test starts updates the file, also not with an
// environment that a package variable saved.
//
// This has to happen before any package can read the environment. The package
// therefore imports nothing but syscall, which every such package imports too,
// and its path starts with "+initfirst/" through the 'importmap' attribute. Go
// initializes packages in the order of their paths as far as their imports
// allow, so this one comes right after syscall. See the comment of package chdir.
package prematureexit

import "syscall"

// WrappedEnv hands the file from the test wrapper to the test executable that
// it starts.
const WrappedEnv = "GO_TEST_WRAPPED_PREMATURE_EXIT_FILE"

// File is the file that this process has to update, as Bazel started it as a
// go_test or the test wrapper handed it on, or "".
var File string

func init() {
	public := take("TEST_PREMATURE_EXIT_FILE")
	File = take(WrappedEnv)
	if fromBazel, _ := syscall.Getenv("GO_TEST_RUN_FROM_BAZEL"); fromBazel != "" && File == "" {
		File = public
	}
}

func take(name string) string {
	value, _ := syscall.Getenv(name)
	_ = syscall.Unsetenv(name)
	return value
}
