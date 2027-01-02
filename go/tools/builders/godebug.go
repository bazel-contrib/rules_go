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
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/build"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// The default GODEBUG of a binary is computed by the go command of the SDK
// that links it rather than by rules_go: the SDK knows its own module file
// grammar, which GODEBUG settings exist and which of them changed after the
// language version of the main module. The link builder gives it a module that
// stands in for the main module and a main package with the //go:debug
// directives of the binary, and asks "go list" for the package's
// DefaultGODEBUG, as the go command does when it builds the binary.

// godebugDirective is a //go:debug comment, or another comment that starts
// with "//go:debug", in the header of a Go source file. The go command
// decides which of them are directives and whether they are valid.
type godebugDirective struct {
	// Pos is the position of the comment in the original source file, as
	// file:line:column.
	Pos string
	// Text is the comment, including the leading "//".
	Text string
}

// collectGodebugDirectives returns the comments that start with "//go:debug"
// before the package clause of srcs, which go/build reports as directives.
func collectGodebugDirectives(srcs []fileInfo) ([]godebugDirective, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	var directives []godebugDirective
	for _, src := range srcs {
		if src.parsed == nil {
			continue
		}
		filename := src.filename
		if rel, err := filepath.Rel(cwd, filename); err == nil {
			filename = rel
		}
		for _, group := range src.parsed.Comments {
			if group.Pos() >= src.parsed.Package {
				break
			}
			for _, c := range group.List {
				if !strings.HasPrefix(c.Text, "//go:debug") {
					continue
				}
				p := src.fset.Position(c.Slash)
				directives = append(directives, godebugDirective{
					Pos:  fmt.Sprintf("%s:%d:%d", filename, p.Line, p.Column),
					Text: c.Text,
				})
			}
		}
	}
	return directives, nil
}

// writeGodebugDirectives writes directives to path, one per line as
// "pos\ttext".
func writeGodebugDirectives(path string, directives []godebugDirective) error {
	var out strings.Builder
	for _, d := range directives {
		fmt.Fprintf(&out, "%s\t%s\n", d.Pos, d.Text)
	}
	return os.WriteFile(path, []byte(out.String()), 0o666)
}

// readGodebugDirectives reads a file written by writeGodebugDirectives.
func readGodebugDirectives(path string) ([]godebugDirective, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var directives []godebugDirective
	s := bufio.NewScanner(f)
	for s.Scan() {
		pos, text, ok := strings.Cut(s.Text(), "\t")
		if !ok {
			return nil, fmt.Errorf("%s: malformed line %q", path, s.Text())
		}
		directives = append(directives, godebugDirective{Pos: pos, Text: text})
	}
	return directives, s.Err()
}

// godebugModFile is the part of the output of "go mod edit -json" and
// "go work edit -json" used here.
type godebugModFile struct {
	Go      string
	Require []struct{ Path string }
	Use     []struct{ DiskPath string }
}

// defaultGODEBUG asks the go command of the SDK for the default GODEBUG of a
// main package.
//
// mainModuleFile is the go.mod or go.work file of the main module, or empty if
// there is none. Like the go command outside of a module, no setting then gets
// its old value unless a //go:debug default= directive asks for it.
// directives are the //go:debug directives of each package that makes up the
// main package: the main package itself, or the package under test with its
// test files and then its external test files, in that order. The go command
// validates the directives of each package separately and lets later ones
// override earlier ones.
//
// GOFIPS140 is not taken into account here.
func defaultGODEBUG(goenv *env, mainModuleFile string, directives [][]godebugDirective) (string, error) {
	hasDirectives := false
	for _, d := range directives {
		hasDirectives = hasDirectives || len(d) > 0
	}
	if mainModuleFile == "" && !hasDirectives {
		// No setting has an old value and none is set.
		return "", nil
	}

	tmpDir, err := os.MkdirTemp("", "godebug")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	// Everything the go command could write or read beyond the files here is
	// kept in tmpDir, and it must neither download anything nor switch to
	// another toolchain.
	goEnv := []string{
		"GO111MODULE=on",
		"GOENV=off",
		"GOFLAGS=",
		"GOFIPS140=",
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"GOSUMDB=off",
		"GOCACHE=" + filepath.Join(tmpDir, "cache"),
		"GOMODCACHE=" + filepath.Join(tmpDir, "modcache"),
		"GOPATH=" + filepath.Join(tmpDir, "gopath"),
		"GOWORK=off",
		"GOROOT=" + abs(goenv.sdk),
	}
	goCmd := func(dir string, args ...string) ([]byte, error) {
		cmdArgs := goenv.goCmd(args[0], args[1:]...)
		cmd := exec.Command(abs(cmdArgs[0]), cmdArgs[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), goEnv...)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("%s", strings.TrimSpace(stderr.String()))
		}
		return out, nil
	}

	// The builder is built with the SDK whose go command is asked, so its
	// release tags end with the SDK's language version.
	tags := build.Default.ReleaseTags
	hasGo121 := false
	for _, tag := range tags {
		hasGo121 = hasGo121 || tag == "go1.21"
	}
	if !hasGo121 {
		// The go command has no default GODEBUG before Go 1.21.
		return "", nil
	}
	sdkLang := strings.TrimPrefix(tags[len(tags)-1], "go")

	// The main package is in tmpDir/p, which is also the module in workspace
	// mode.
	pkgDir := filepath.Join(tmpDir, "p")
	if err := os.Mkdir(pkgDir, 0o777); err != nil {
		return "", err
	}
	// fallbacks edit the copy of the main module file for another attempt
	// each if the go command fails with it as is. They are tried in order and
	// only when needed, since the go command reports problems with the file
	// itself at the right line only for the original.
	var fallbacks [][]string
	var goEdit func(edits []string) error
	switch base := filepath.Base(mainModuleFile); {
	case mainModuleFile == "":
		// The go command uses the language version of the toolchain outside
		// of a module.
		mod := fmt.Sprintf("module rules_go_godebug\n\ngo %s\n", sdkLang)
		if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte(mod), 0o666); err != nil {
			return "", err
		}

	case base == "go.mod" || base == "go.work":
		// The file is used as is wherever possible, so that the go command
		// reports problems with it at the right line.
		copyPath := filepath.Join(tmpDir, base)
		content, err := os.ReadFile(mainModuleFile)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(copyPath, content, 0o666); err != nil {
			return "", err
		}
		verb := strings.TrimPrefix(base, "go.")
		goEdit = func(edits []string) error {
			args := append([]string{verb, "edit"}, edits...)
			if _, err := goCmd(tmpDir, append(args, copyPath)...); err != nil {
				return fmt.Errorf("%s: %v", mainModuleFile, err)
			}
			return nil
		}
		out, err := goCmd(tmpDir, verb, "edit", "-json", copyPath)
		if err != nil {
			return "", fmt.Errorf("%s: %v", mainModuleFile, err)
		}
		var modFile godebugModFile
		if err := json.Unmarshal(out, &modFile); err != nil {
			return "", fmt.Errorf("parsing output of go %s edit -json: %v", verb, err)
		}
		if base == "go.mod" {
			// The go command loads the go.mod files of all requirements, which
			// aren't available, if the module graph isn't pruned (go 1.16 and
			// earlier). They don't affect the default GODEBUG.
			var edits []string
			for _, r := range modFile.Require {
				edits = append(edits, "-droprequire="+r.Path)
			}
			if len(edits) > 0 {
				fallbacks = append(fallbacks, edits)
			}
		} else {
			// The modules of the workspace aren't available. The main package
			// is in a workspace module of its own instead.
			var edits []string
			for _, u := range modFile.Use {
				edits = append(edits, "-dropuse="+u.DiskPath)
			}
			if err := goEdit(append(edits, "-use=./p")); err != nil {
				return "", err
			}
			if err := os.WriteFile(filepath.Join(pkgDir, "go.mod"), []byte("module rules_go_godebug\n"), 0o666); err != nil {
				return "", err
			}
			goEnv = append(goEnv, "GOWORK="+copyPath)
		}
		if modFile.Go != "" {
			// The go command would switch to a newer toolchain if the file
			// requires one. Build as with a module that requires the SDK's
			// version instead, in which no setting has an old value.
			fallbacks = append(fallbacks, []string{"-go=" + sdkLang, "-toolchain=none"})
		}

	default:
		return "", fmt.Errorf("%s: expected a go.mod or go.work file", mainModuleFile)
	}

	// The main package has all directives, in order. The go command ignores
	// invalid ones here, which are reported below.
	var mainSrc strings.Builder
	for _, list := range directives {
		for _, d := range list {
			mainSrc.WriteString(d.Text + "\n")
		}
	}
	mainSrc.WriteString("package main\n")
	if err := writeFileInDir(filepath.Join(pkgDir, "main", "main.go"), mainSrc.String()); err != nil {
		return "", err
	}

	// The go command checks the directives of each package when it compiles
	// it. "go build -n" does so without running the compiler. Directive i of
	// package n is on line i+1 of vn/d.go, which is mapped back to the
	// position of the directive in the error message.
	if hasDirectives {
		var pkgs []string
		for n, list := range directives {
			if len(list) == 0 {
				continue
			}
			var src strings.Builder
			for _, d := range list {
				src.WriteString(d.Text + "\n")
			}
			src.WriteString("package v\n")
			if err := writeFileInDir(filepath.Join(pkgDir, fmt.Sprintf("v%d", n), "d.go"), src.String()); err != nil {
				return "", err
			}
			pkgs = append(pkgs, fmt.Sprintf("./v%d", n))
		}
		if _, err := goCmd(pkgDir, append([]string{"build", "-n"}, pkgs...)...); err != nil {
			return "", godebugDirectiveError(err.Error(), directives)
		}
	}

	out, err := goCmd(pkgDir, "list", "-f", "{{.DefaultGODEBUG}}", "./main")
	for _, edits := range fallbacks {
		if err == nil || goEdit(edits) != nil {
			break
		}
		if fallbackOut, fallbackErr := goCmd(pkgDir, "list", "-f", "{{.DefaultGODEBUG}}", "./main"); fallbackErr == nil {
			out, err = fallbackOut, nil
		}
	}
	if err != nil {
		if mainModuleFile != "" {
			return "", fmt.Errorf("computing the default GODEBUG from %s: %v", mainModuleFile, err)
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

var godebugDirectivePos = regexp.MustCompile(`(?:\./)?v(\d+)/d\.go:(\d+):\d+`)

// godebugDirectiveError keeps the errors about //go:debug directives in the
// output of "go build -n" and replaces their positions with the original ones.
func godebugDirectiveError(output string, directives [][]godebugDirective) error {
	var lines []string
	for _, line := range strings.Split(output, "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, godebugDirectivePos.ReplaceAllStringFunc(line, func(pos string) string {
			m := godebugDirectivePos.FindStringSubmatch(pos)
			n, _ := strconv.Atoi(m[1])
			i, _ := strconv.Atoi(m[2])
			if n < len(directives) && i >= 1 && i <= len(directives[n]) {
				return directives[n][i-1].Pos
			}
			return pos
		}))
	}
	return errors.New(strings.Join(lines, "\n"))
}

// withGodebug returns the GODEBUG setting godebug with key=value added unless
// it already sets key, with the settings sorted by key as the go command does.
func withGodebug(godebug, key, value string) string {
	var settings []string
	if godebug != "" {
		settings = strings.Split(godebug, ",")
	}
	for _, s := range settings {
		if k, _, _ := strings.Cut(s, "="); k == key {
			return godebug
		}
	}
	settings = append(settings, key+"="+value)
	sort.Slice(settings, func(i, j int) bool {
		ki, _, _ := strings.Cut(settings[i], "=")
		kj, _, _ := strings.Cut(settings[j], "=")
		return ki < kj
	})
	return strings.Join(settings, ",")
}

func writeFileInDir(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o666)
}
