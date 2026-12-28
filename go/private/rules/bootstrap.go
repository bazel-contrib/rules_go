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

	// This is the default GOCACHE, so the builds below reuse the packages that
	// go run compiled for this program. Naming it explicitly keeps them, and the
	// cleanup, away from a cache configured by the SDK or the environment.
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
		"GOFIPS140=", // Use the SDK's default.
	)
	runGo := func(args ...string) error {
		cmd := exec.Command(goBinary, args...)
		cmd.Env = env
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}

	// Cleanup is best effort. Windows can't delete this program if go run
	// started it from a cache left behind by an interrupted action.
	defer func() {
		runGo("clean", "-modcache") // The module cache is read-only.
		os.RemoveAll(cache)
		// The parent go run still writes trim.txt when it exits.
		os.MkdirAll(cache, 0o777)
	}()

	// Clear the build ID to make the binaries reproducible.
	build := []string{"build", "-trimpath", `-ldflags=-buildid="" ` + os.Getenv("LD_FLAGS"), "-o"}
	if err := runGo(append(build, pack, "cmd/pack")...); err != nil {
		return err
	}
	if err := runGo(append(build, covdata, "cmd/covdata")...); err != nil {
		return err
	}
	return runGo(append(append(build, builder), builderSrcs...)...)
}
