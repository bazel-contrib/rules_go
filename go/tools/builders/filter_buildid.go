// Copyright 2018 The Bazel Authors. All rights reserved.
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

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

// outputRoot is the start of the execution root relative paths of all output
// directories.
const outputRoot = "bazel-out/"

// filterBuildID executes the tool on the command line, filtering out any
// -buildid arguments and the linker flags that cgo must not record. It is
// intended to be used with -toolexec.
func filterBuildID(args []string) error {
	newArgs := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "-buildid" {
			i++
			continue
		}
		newArgs = append(newArgs, arg)
	}
	if len(newArgs) > 0 && strings.TrimSuffix(filepath.Base(newArgs[0]), ".exe") == "cgo" {
		for i, arg := range newArgs {
			if ldflags, ok := strings.CutPrefix(arg, "-ldflags="); ok {
				newArgs[i] = "-ldflags=" + dropOutputDirLdflags(ldflags)
			}
		}
		// Before Go 1.23 the flags are in the environment.
		os.Setenv("CGO_LDFLAGS", dropOutputDirLdflags(os.Getenv("CGO_LDFLAGS")))
	}
	if runtime.GOOS == "windows" {
		cmd := exec.Command(newArgs[0], newArgs[1:]...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	} else {
		return syscall.Exec(newArgs[0], newArgs, os.Environ())
	}
}

// dropOutputDirLdflags removes the flags that name an output directory from the
// quoted flags that the go command passes to cgo. They would make the archives
// differ between configurations, and GoLink passes them itself. The other flags
// are kept: they can have an effect on the libraries that follow them, and GoLink
// doesn't pass the ones of C toolchain features that only the standard library
// has.
func dropOutputDirLdflags(ldflags string) string {
	var quoted, flags []string
	for rest := strings.TrimSpace(ldflags); rest != ""; rest = strings.TrimSpace(rest) {
		q, err := strconv.QuotedPrefix(rest)
		if err != nil {
			return ldflags
		}
		flag, err := strconv.Unquote(q)
		if err != nil {
			return ldflags
		}
		quoted = append(quoted, q)
		flags = append(flags, flag)
		rest = rest[len(q):]
	}
	var kept []string
	for start, end := 0, 0; start < len(flags); start = end {
		end = start + ldflagLen(flags[start:])
		if !strings.Contains(strings.Join(flags[start:end], " "), outputRoot) {
			kept = append(kept, quoted[start:end]...)
		}
	}
	return strings.Join(kept, " ")
}

// ldflagsWithPathArg are the flags of C compilers and linkers that take a path
// from the next argument.
var ldflagsWithPathArg = map[string]bool{
	"-B":                     true,
	"-F":                     true,
	"-L":                     true,
	"-R":                     true,
	"-T":                     true,
	"--dynamic-linker":       true,
	"-dynamic-linker":        true,
	"--dynamic-list":         true,
	"-exported_symbols_list": true,
	"-force_load":            true,
	"-gcc-toolchain":         true,
	"-isysroot":              true,
	"--just-symbols":         true,
	"-resource-dir":          true,
	"-rpath":                 true,
	"--rpath":                true,
	"-rpath-link":            true,
	"--rpath-link":           true,
	"--sysroot":              true,
	"-syslibroot":            true,
	"--version-script":       true,
}

// ldflagLen returns the number of arguments that the first flag in flags has,
// including its value.
func ldflagLen(flags []string) int {
	n := 1
	flag := strings.TrimPrefix(flags[0], "-Wl,")
	if flag == "-Xlinker" && len(flags) > 1 {
		n = 2
		flag = flags[1]
	}
	if ldflagsWithPathArg[flag] && len(flags) > n {
		if flags[n] == "-Xlinker" && len(flags) > n+1 {
			n++
		}
		n++
	}
	return n
}
