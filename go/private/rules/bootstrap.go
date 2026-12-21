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
	if err := setBuildCache(os.Args[4]); err != nil {
		log.Fatal(err)
	}
	tool := goTool{path: goBinary, ldflags: os.Getenv("LD_FLAGS")}
	err = bootstrap(tool, os.Args[2], os.Args[3], os.Args[4], os.Args[5:])
	// The parent go run still needs the cache directory to update trim.txt.
	if err := errors.Join(err, tool.run("clean", "-cache")); err != nil {
		log.Fatal(err)
	}
}

// Pin both the builds and go clean to the cache used by the parent go run.
func setBuildCache(builder string) error {
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(builder+".home", dir)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("refusing to clean a cache outside the bootstrap home")
	}
	cache, err := filepath.Abs(filepath.Join(dir, "go-build"))
	if err != nil {
		return err
	}
	return os.Setenv("GOCACHE", cache)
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
	// In GOPATH mode the build ID includes the absolute source path.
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
