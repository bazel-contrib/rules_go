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
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

func main() {
	log.SetFlags(0)
	err := bootstrap(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6:])
	if err != nil {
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
	runGo := func(args ...string) error {
		cmd := exec.Command(goBinary, args...)
		cmd.Env = append(os.Environ(),
			"GOMODCACHE="+filepath.Join(home, "mod"),
			"GOFIPS140=", // Restore the SDK's setting.
		)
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
		removeFiles(home)
	}()

	if err := build(pack, "cmd/pack"); err != nil {
		return err
	}
	if err := build(covdata, "cmd/covdata"); err != nil {
		return err
	}
	return build(builder, builderSrcs...)
}

// removeFiles keeps directories since go run still needs its cache directory.
func removeFiles(dir string) {
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			err = os.Remove(path)
		}
		if err != nil {
			log.Printf("bootstrap cleanup: %v", err)
		}
		return nil
	})
}
