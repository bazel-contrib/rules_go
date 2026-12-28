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
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func main() {
	log.SetFlags(0)
	if err := bootstrap(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6:]); err != nil {
		log.Fatal(err)
	}
}

func bootstrap(goBinary, home, pack, covdata, builder string, builderSrcs []string) error {
	// On macOS, an unresolved SDK path makes go:embed see sandbox symlinks.
	// Elsewhere, keep the symlink since the SDK may depend on its name.
	if runtime.GOOS == "darwin" {
		resolved, err := filepath.EvalSymlinks(goBinary)
		if err != nil {
			return err
		}
		goBinary = resolved
	}

	home, err := filepath.Abs(home)
	if err != nil {
		return err
	}
	cache, err := goCache(goBinary, home)
	if err != nil {
		return err
	}
	env := append(os.Environ(),
		"GOMODCACHE="+filepath.Join(home, "mod"),
		"GOFIPS140=", // Restore the SDK's setting.
	)

	runGo := func(args ...string) error {
		cmd := exec.Command(goBinary, args...)
		cmd.Env = env
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("go %s: %w", args[0], err)
		}
		return nil
	}
	build := func(out string, srcs ...string) error {
		ldflags := `-ldflags=-buildid="" ` + os.Getenv("LD_FLAGS")
		return runGo(append([]string{"build", "-trimpath", ldflags, "-o", out}, srcs...)...)
	}

	defer func() {
		logError(runGo("clean", "-modcache"))
		logError(os.RemoveAll(home))
		logError(os.MkdirAll(cache, 0o777)) // go run writes to it on exit.
	}()

	if err := build(pack, "cmd/pack"); err != nil {
		return err
	}
	if err := build(covdata, "cmd/covdata"); err != nil {
		return err
	}
	return build(builder, builderSrcs...)
}

// goCache returns the SDK's default cache directory, which must be in home.
func goCache(goBinary, home string) (string, error) {
	cmd := exec.Command(goBinary, "env", "GOCACHE")
	// The SDK's GOFLAGS can change the output of go env.
	cmd.Env = append(os.Environ(), "GOFLAGS=-json=false")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go env GOCACHE: %w", err)
	}
	cache, err := filepath.Abs(strings.TrimSpace(string(out)))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(cache, home+string(filepath.Separator)) {
		return "", fmt.Errorf("go env GOCACHE: %s is not in %s", cache, home)
	}
	return cache, nil
}

func logError(err error) {
	if err != nil {
		log.Printf("bootstrap cleanup: %v", err)
	}
}
