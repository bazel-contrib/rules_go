package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const (
	// stdlibRootPlaceholder stands for the output root of the standard library,
	// such as "bazel-out/k8-fastbuild/", in the linker flags that cgo records in
	// its archives. C toolchain flags can name files under it, which would make
	// the archives differ between configurations that are otherwise equal.
	// Keep in sync with _STDLIB_ROOT_PLACEHOLDER in go/private/actions/stdlib.bzl.
	stdlibRootPlaceholder = "__GO_BAZEL_STDLIB_ROOT__/"
	// stdlibRootEnv holds the output root that the cc wrapper puts back.
	stdlibRootEnv = "GO_CC_STDLIB_ROOT"
)

// outputRoot returns the start of the execution root relative path that names
// the configuration, such as "bazel-out/k8-fastbuild/", or "" if there is none.
func outputRoot(path string) string {
	segments := strings.SplitN(filepath.ToSlash(path), "/", 3)
	if len(segments) < 3 || segments[0] != "bazel-out" {
		return ""
	}
	return segments[0] + "/" + segments[1] + "/"
}

// restoreStdlibRoot puts root back in place of stdlibRootPlaceholder in the
// arguments of the C compiler. If they are too long, the Go linker writes all of
// them to a response file and passes only that.
func restoreStdlibRoot(args []string, root string) error {
	for i, arg := range args {
		args[i] = strings.ReplaceAll(arg, stdlibRootPlaceholder, root)
	}
	// An "@" elsewhere, such as in "-rpath @loader_path", names no file.
	if len(args) != 1 {
		return nil
	}
	file, ok := strings.CutPrefix(args[0], "@")
	if !ok {
		return nil
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if !bytes.Contains(data, []byte(stdlibRootPlaceholder)) {
		return nil
	}
	// The Go linker writes each argument with %q, so root goes inside quotes.
	quoted := strconv.Quote(root)
	data = bytes.ReplaceAll(data, []byte(stdlibRootPlaceholder), []byte(quoted[1:len(quoted)-1]))
	return os.WriteFile(file, data, 0o666)
}

func cc(args []string) error {
	cc := os.Getenv("GO_CC")
	if cc == "" {
		return errors.New("GO_CC environment variable not set")
	}
	ccroot := os.Getenv("GO_CC_ROOT")
	if ccroot == "" {
		return errors.New("GO_CC_ROOT environment variable not set")
	}

	if root := os.Getenv(stdlibRootEnv); root != "" {
		if err := restoreStdlibRoot(args, root); err != nil {
			return err
		}
	}

	normalized := []string{cc}
	normalized = append(normalized, args...)
	transformArgs(normalized, cgoAbsEnvFlags, func(s string) string {
		if strings.HasPrefix(s, cgoAbsPlaceholder) {
			trimmed := strings.TrimPrefix(s, cgoAbsPlaceholder)
			abspath := filepath.Join(ccroot, trimmed)
			if _, err := os.Stat(abspath); err == nil {
				// Only return the abspath if it exists, otherwise it
				// means that either it won't have any effect or the original
				// value was not a relpath (e.g. a path with a XCODE placehold from
				// macos cc_wrapper)
				return abspath
			}
			return trimmed
		}
		return s
	})
	if runtime.GOOS == "windows" {
		cmd := exec.Command(normalized[0], normalized[1:]...)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	} else {
		// A -extld in gc_linkopts can be the name of a program in PATH.
		path, err := exec.LookPath(normalized[0])
		if err != nil {
			return err
		}
		return syscall.Exec(path, normalized, os.Environ())
	}
}
