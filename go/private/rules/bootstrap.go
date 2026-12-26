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
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
)

func main() {
	log.SetFlags(0)
	// On macOS, an unresolved SDK path makes go:embed see sandbox symlinks.
	goBinary, err := filepath.EvalSymlinks(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}

	builder := os.Args[4]
	if err := configureFIPS(builder); err != nil {
		log.Fatal(err)
	}

	tool := goTool{path: goBinary, ldflags: os.Getenv("LD_FLAGS")}
	err = bootstrap(tool, os.Args[2], os.Args[3], builder, os.Args[5:])
	// The parent go run still needs the cache directory to update trim.txt.
	if err := errors.Join(err, tool.run("clean", "-cache", "-modcache")); err != nil {
		log.Fatal(err)
	}
}

// FIPS snapshots need an absolute module cache before we restore the SDK's setting.
func configureFIPS(builder string) error {
	modCache, err := filepath.Abs(builder + ".modcache")
	if err != nil {
		return err
	}
	if err := os.Setenv("GOMODCACHE", modCache); err != nil {
		return err
	}
	return os.Unsetenv("GOFIPS140")
}

func bootstrap(tool goTool, pack, covdata, builder string, sources []string) error {
	if err := tool.build(pack, "cmd/pack"); err != nil {
		return err
	}
	if err := tool.build(covdata, "cmd/covdata"); err != nil {
		return err
	}
	return tool.build(builder, sources...)
}

type goTool struct {
	path    string
	ldflags string
}

func (tool goTool) build(output string, sources ...string) error {
	// Clear the build ID to make the binary reproducible.
	ldflags := `-ldflags=-buildid="" ` + tool.ldflags
	args := []string{"build", "-trimpath", ldflags, "-o", output}
	return tool.run(append(args, sources...)...)
}

func (tool goTool) run(args ...string) error {
	cmd := exec.Command(tool.path, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
