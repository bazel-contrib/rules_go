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

package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	log.SetFlags(0)
	if err := bootstrap(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5:]); err != nil {
		log.Fatal(err)
	}
}

func bootstrap(goBinary, pack, covdata, builder string, builderSrcs []string) error {
	// On macOS, an unresolved SDK path makes go:embed see sandbox symlinks.
	goBinary, err := filepath.EvalSymlinks(goBinary)
	if err != nil {
		return err
	}

	userCache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	cache, err := filepath.Abs(filepath.Join(userCache, "go-build"))
	if err != nil {
		return err
	}
	env := append(os.Environ(),
		"GOCACHE="+cache,
		"GOMODCACHE="+filepath.Join(cache, "mod"),
		"GOFIPS140=", // Restore the SDK's setting.
	)

	runGo := func(args ...string) error {
		cmd := exec.Command(goBinary, args...)
		cmd.Env = env
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
	build := func(out string, srcs ...string) error {
		ldflags := `-ldflags=-buildid="" ` + os.Getenv("LD_FLAGS")
		return runGo(append([]string{"build", "-trimpath", ldflags, "-o", out}, srcs...)...)
	}

	defer func() {
		runGo("clean", "-modcache")
		os.RemoveAll(cache)
		os.MkdirAll(cache, 0o777) // go run writes to it on exit.
	}()

	if err := build(pack, "cmd/pack"); err != nil {
		return err
	}
	if err := build(covdata, "cmd/covdata"); err != nil {
		return err
	}
	return build(builder, builderSrcs...)
}
