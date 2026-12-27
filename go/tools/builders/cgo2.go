// Copyright 2019 The Bazel Authors. All rights reserved.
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

// cgo2.go provides new cgo functionality for use by the GoCompilePkg action.
// We can't use the functionality in cgo.go, since it relies too heavily
// on logic in cgo.bzl. Ideally, we'd be able to replace cgo.go with this
// file eventually, but not until Bazel gives us enough toolchain information
// to compile ObjC files.

package main

import (
	"bytes"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// cgo2 processes a set of mixed source files with cgo.
func cgo2(goenv *env, goSrcs, cgoSrcs, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, sSrcs, hSrcs []string, packagePath, packageName string, cc string, cppFlags, cFlags, cxxFlags, objcFlags, objcxxFlags, ldFlags []string, cgoExportHPath string, cgoGoSrcsPath string) (srcDir string, allGoSrcs, cObjs []string, err error) {
	// Report an error if the C/C++ toolchain wasn't configured.
	if cc == "" {
		err := cgoError(cgoSrcs[:])
		err = append(err, cSrcs...)
		err = append(err, cxxSrcs...)
		err = append(err, objcSrcs...)
		err = append(err, objcxxSrcs...)
		err = append(err, sSrcs...)
		return "", nil, nil, err
	}

	// If we only have C/C++ sources without cgo, just compile and pack them
	// without generating code. The Go command forbids this, but we've
	// historically allowed it.
	// TODO(jayconrod): this doesn't write CGO_LDFLAGS into the archive. We
	// might miss dependencies like -lstdc++ if they aren't referenced in
	// some other way.
	if len(cgoSrcs) == 0 {
		cObjs, err = compileCSources(goenv, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, sSrcs, hSrcs, cc, cppFlags, cFlags, cxxFlags, objcFlags, objcxxFlags)
		return ".", nil, cObjs, err
	}

	workDir, cleanup, err := goenv.workDir()
	if err != nil {
		return "", nil, nil, err
	}
	defer cleanup()

	gen, err := generateCgoSources(goenv, workDir, "cgo", cgoSrcs, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, hSrcs, packagePath, cppFlags, cFlags, ldFlags, cgoExportHPath)
	if err != nil {
		return "", nil, nil, err
	}
	workDir = gen.workDir

	// Compile C, C++, Objective-C/C++, and assembly code.
	defaultCFlags := defaultCFlags(workDir, cc)
	combinedCFlags := combineFlags(cppFlags, gen.hdrIncludes, cFlags, defaultCFlags)
	asmCFlags := combineFlags(cppFlags, cFlags, defaultCFlags)
	for _, lang := range []struct{ srcs, flags []string }{
		{gen.genCSrcs, combinedCFlags},
		{cSrcs, combinedCFlags},
		{cxxSrcs, combineFlags(cppFlags, gen.hdrIncludes, cxxFlags, defaultCFlags)},
		{objcSrcs, combineFlags(cppFlags, gen.hdrIncludes, objcFlags, defaultCFlags)},
		{objcxxSrcs, combineFlags(cppFlags, gen.hdrIncludes, objcxxFlags, defaultCFlags)},
		{sSrcs, asmCFlags},
	} {
		for _, src := range lang.srcs {
			obj := filepath.Join(workDir, fmt.Sprintf("_x%d.o", len(cObjs)))
			cObjs = append(cObjs, obj)
			if err := cCompile(goenv, src, cc, lang.flags, obj); err != nil {
				return "", nil, nil, err
			}
		}
	}

	mainObj := filepath.Join(workDir, "_cgo_main.o")
	if err := cCompile(goenv, gen.cgoMainC, cc, combinedCFlags, mainObj); err != nil {
		return "", nil, nil, err
	}

	// Link cgo binary and use the symbols to generate _cgo_import.go.
	mainBin := filepath.Join(workDir, "_cgo_.o") // .o is a lie; it's an executable
	args := append([]string{cc, "-o", mainBin, mainObj}, cObjs...)
	args = append(args, gen.combinedLdFlags...)
	var originalErrBuf bytes.Buffer
	if err := goenv.runCommandToFile(os.Stdout, &originalErrBuf, args); err != nil {
		// If linking the binary for cgo fails, this is usually because the
		// object files reference external symbols that can't be resolved yet.
		// Since the binary is only produced to have its symbols read by the cgo
		// command, there is no harm in trying to build it allowing unresolved
		// symbols - the real link that happens at the end will fail if they
		// rightfully can't be resolved.
		var allowUnresolvedSymbolsLdFlag string
		switch os.Getenv("GOOS") {
		case "windows":
			// MinGW's linker doesn't seem to support --unresolved-symbols
			// and MSVC isn't supported at all.
			os.Stderr.Write(relativizePaths(originalErrBuf.Bytes()))
			return "", nil, nil, err
		case "darwin", "ios":
			allowUnresolvedSymbolsLdFlag = "-Wl,-undefined,dynamic_lookup"
		default:
			allowUnresolvedSymbolsLdFlag = "-Wl,--unresolved-symbols=ignore-all"
		}
		// Print and return the original error if we can't link the binary with
		// the additional linker flags as they may simply be incorrect for the
		// particular compiler/linker pair and would obscure the true reason for
		// the failure of the original command.
		if err2 := goenv.runCommandToFile(
			os.Stdout,
			ioutil.Discard,
			append(args, allowUnresolvedSymbolsLdFlag),
		); err2 != nil {
			os.Stderr.Write(relativizePaths(originalErrBuf.Bytes()))
			return "", nil, nil, err
		}
		// Do not print the original error - rerunning the command with the
		// additional linker flag fixed it.
	}

	cgoImportsGo := filepath.Join(workDir, "_cgo_imports.go")
	args = goenv.goTool("cgo", "-dynpackage", packageName, "-dynimport", mainBin, "-dynout", cgoImportsGo)
	if err := goenv.runCommand(args); err != nil {
		return "", nil, nil, err
	}
	gen.genGoSrcs = append(gen.genGoSrcs, cgoImportsGo)
	if cgoGoSrcsPath != "" {
		if err := copyGeneratedGoSrcs(gen.genGoSrcs, cgoGoSrcsPath); err != nil {
			return "", nil, nil, err
		}
	}

	// Copy regular Go source files into the work directory so that we can
	// use -trimpath=workDir.
	goBases, err := gatherSrcs(workDir, goSrcs)
	if err != nil {
		return "", nil, nil, err
	}

	allGoSrcs = make([]string, len(goSrcs)+len(gen.genGoSrcs))
	for i := range goSrcs {
		allGoSrcs[i] = filepath.Join(workDir, goBases[i])
	}
	copy(allGoSrcs[len(goSrcs):], gen.genGoSrcs)
	return workDir, allGoSrcs, cObjs, nil
}

func cgo2GeneratedGoSrcsForNogo(goenv *env, cgoSrcs, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, hSrcs []string, packagePath string, cc string, cppFlags, cFlags, ldFlags []string, cgoGoSrcsPath string, cgoImportsSrc string) error {
	if cc == "" {
		err := cgoError(cgoSrcs[:])
		err = append(err, cSrcs...)
		err = append(err, cxxSrcs...)
		err = append(err, objcSrcs...)
		err = append(err, objcxxSrcs...)
		return err
	}
	if len(cgoSrcs) == 0 {
		return nil
	}

	workDir, cleanup, err := goenv.workDir()
	if err != nil {
		return err
	}
	defer cleanup()

	gen, err := generateCgoSources(goenv, workDir, "cgo_nogo", cgoSrcs, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, hSrcs, packagePath, cppFlags, cFlags, ldFlags, "")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cgoGoSrcsPath, 0777); err != nil {
		return err
	}
	gen.genGoSrcs = append(gen.genGoSrcs, cgoImportsSrc)
	return copyGeneratedGoSrcs(gen.genGoSrcs, cgoGoSrcsPath)
}

type cgoGenResult struct {
	workDir         string
	hdrIncludes     []string
	combinedLdFlags []string
	genGoSrcs       []string
	genCSrcs        []string
	cgoMainC        string
}

func generateCgoSources(goenv *env, baseWorkDir, subdir string, cgoSrcs, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, hSrcs []string, packagePath string, cppFlags, cFlags, ldFlags []string, cgoExportHPath string) (*cgoGenResult, error) {
	// cgo2 will gather sources into a single temporary directory, since nogo
	// scanners might want to include or exclude these sources we need to ensure
	// that a fragment of the path is stable and human friendly enough to be
	// referenced in nogo configuration.
	workDir := filepath.Join(baseWorkDir, subdir, packagePath)
	if err := os.MkdirAll(workDir, 0700); err != nil {
		return nil, err
	}

	// Filter out -lstdc++ and -lc++ from ldflags if we don't have C++ sources,
	// and set CGO_LDFLAGS. These flags get written as special comments into cgo
	// generated sources. The compiler encodes those flags in the compiled .a
	// file, and the linker passes them on to the external linker.
	haveCxx := len(cxxSrcs)+len(objcxxSrcs) > 0
	if !haveCxx {
		for _, f := range ldFlags {
			if strings.HasSuffix(f, ".a") {
				// These flags come from cdeps options. Assume C++.
				haveCxx = true
				break
			}
		}
	}
	var combinedLdFlags []string
	if haveCxx {
		combinedLdFlags = append(combinedLdFlags, ldFlags...)
	} else {
		for _, f := range ldFlags {
			if f != "-lc++" && f != "-lstdc++" {
				combinedLdFlags = append(combinedLdFlags, f)
			}
		}
	}
	combinedLdFlags = append(combinedLdFlags, defaultLdFlags()...)

	// go 1.23+ supports ldflags file.
	// https://go-review.googlesource.com/c/go/+/584655
	canUseLdflagsFile, err := onVersionOrHigher(23)
	if err != nil {
		return nil, err
	}

	var ldflagsFile *os.File
	combinedLdFlagsStr := quoteLdFlags(combinedLdFlags)
	if canUseLdflagsFile {
		// Write linker flags to a temporary file instead of pasing via env variable.
		// This avoids "argument list too long" error with extremely large CGO_LDFLAGS
		// that can exceed system limits.
		// Future versions of `go` may remove support for CGO_LDFLAGS entirely, so
		// use file even for small ldflags.
		// https://go-review.googlesource.com/c/go/+/596615
		ldflagsFile, err = os.CreateTemp("", "cgo-ldflags-*.txt")
		if err != nil {
			return nil, fmt.Errorf("failed to create temporary file for ldflags: %w", err)
		}
		defer os.Remove(ldflagsFile.Name())
		if _, err := ldflagsFile.WriteString(formatLdFlagsFileContent(combinedLdFlagsStr)); err != nil {
			ldflagsFile.Close()
			return nil, fmt.Errorf("failed to write ldflags to temporary file: %w", err)
		}
		if err := ldflagsFile.Close(); err != nil {
			return nil, fmt.Errorf("failed to close temporary ldflags file: %w", err)
		}
	} else {
		// Fallback to env variable for backwards compatibility with older `go` versions.
		os.Setenv("CGO_LDFLAGS", combinedLdFlagsStr)
	}

	// If cgo sources are in different directories, gather them into a temporary
	// directory so we can use -srcdir.
	srcDir := filepath.Dir(cgoSrcs[0])
	srcsInSingleDir := true
	for _, src := range cgoSrcs[1:] {
		if filepath.Dir(src) != srcDir {
			srcsInSingleDir = false
			break
		}
	}

	if srcsInSingleDir {
		for i := range cgoSrcs {
			cgoSrcs[i] = filepath.Base(cgoSrcs[i])
		}
	} else {
		srcDir = filepath.Join(workDir, "cgosrcs")
		if err := os.Mkdir(srcDir, 0777); err != nil {
			return nil, err
		}
		copiedSrcs, err := gatherSrcs(srcDir, cgoSrcs)
		if err != nil {
			return nil, err
		}
		cgoSrcs = copiedSrcs
	}

	// Generate Go and C code.
	hdrDirs := map[string]bool{}
	var hdrIncludes []string
	for _, hdr := range hSrcs {
		hdrDir := filepath.Dir(hdr)
		if !hdrDirs[hdrDir] {
			hdrDirs[hdrDir] = true
			hdrIncludes = append(hdrIncludes, "-iquote", hdrDir)
		}
	}
	hdrIncludes = append(hdrIncludes, "-iquote", workDir) // for _cgo_export.h

	// Trim the path in //line comments emitted by cgo.
	trimPath, err := createTrimPath()
	if err != nil {
		return nil, err
	}
	args := goenv.goTool("cgo", "-srcdir", srcDir, "-objdir", workDir, "-trimpath", trimPath)
	if ldflagsFile != nil {
		// The "@" prefix tells cgo to read arguments from the file.
		args = append(args, "-ldflags", "@"+ldflagsFile.Name())
	}
	if packagePath != "" {
		args = append(args, "-importpath", packagePath)
	}
	args = append(args, "--")
	args = append(args, cppFlags...)
	args = append(args, hdrIncludes...)
	args = append(args, cFlags...)
	args = append(args, cgoSrcs...)
	if err := goenv.runCommand(args); err != nil {
		return nil, err
	}
	if unquotes, err := compilerUnquotesLdFlags(runtime.Version()); err != nil {
		return nil, err
	} else if !unquotes {
		if err := unescapeLdFlagDirectives(filepath.Join(workDir, "_cgo_gotypes.go")); err != nil {
			return nil, err
		}
	}

	if cgoExportHPath != "" {
		if err := copyFile(filepath.Join(workDir, "_cgo_export.h"), cgoExportHPath); err != nil {
			return nil, err
		}
	}
	// Note: The tools/gopackagesdriver will break if the naming convention
	// changes for genGoSrcs files. Changes here should be reflected
	// there.
	genGoSrcs := make([]string, 1+len(cgoSrcs))
	genGoSrcs[0] = filepath.Join(workDir, "_cgo_gotypes.go")
	genCSrcs := make([]string, 1+len(cgoSrcs))
	genCSrcs[0] = filepath.Join(workDir, "_cgo_export.c")
	for i, src := range cgoSrcs {
		stem := strings.TrimSuffix(filepath.Base(src), ".go")
		genGoSrcs[i+1] = filepath.Join(workDir, stem+".cgo1.go")
		genCSrcs[i+1] = filepath.Join(workDir, stem+".cgo2.c")
	}
	cgoMainC := filepath.Join(workDir, "_cgo_main.c")
	return &cgoGenResult{
		workDir:         workDir,
		hdrIncludes:     hdrIncludes,
		combinedLdFlags: combinedLdFlags,
		genGoSrcs:       genGoSrcs,
		genCSrcs:        genCSrcs,
		cgoMainC:        cgoMainC,
	}, nil
}

func copyGeneratedGoSrcs(srcs []string, outDir string) error {
	for _, src := range srcs {
		if err := copyFile(src, filepath.Join(outDir, filepath.Base(src))); err != nil {
			return err
		}
	}
	return nil
}

// compileCSources compiles a list of C, C++, Objective-C, Objective-C++,
// and assembly sources into .o files to be packed into the archive.
// It does not run cgo. This is used for packages with "cgo = True" but
// without any .go files that import "C". The Go command forbids this,
// but we have historically allowed it.
func compileCSources(goenv *env, cSrcs, cxxSrcs, objcSrcs, objcxxSrcs, sSrcs, hSrcs []string, cc string, cppFlags, cFlags, cxxFlags, objcFlags, objcxxFlags []string) (cObjs []string, err error) {
	workDir, cleanup, err := goenv.workDir()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	hdrDirs := map[string]bool{}
	var hdrIncludes []string
	for _, hdr := range hSrcs {
		hdrDir := filepath.Dir(hdr)
		if !hdrDirs[hdrDir] {
			hdrDirs[hdrDir] = true
			hdrIncludes = append(hdrIncludes, "-iquote", hdrDir)
		}
	}

	defaultCFlags := defaultCFlags(workDir, cc)
	for _, lang := range []struct{ srcs, flags []string }{
		{cSrcs, combineFlags(cppFlags, hdrIncludes, cFlags, defaultCFlags)},
		{cxxSrcs, combineFlags(cppFlags, hdrIncludes, cxxFlags, defaultCFlags)},
		{objcSrcs, combineFlags(cppFlags, hdrIncludes, objcFlags, defaultCFlags)},
		{objcxxSrcs, combineFlags(cppFlags, hdrIncludes, objcxxFlags, defaultCFlags)},
		{sSrcs, combineFlags(cppFlags, cFlags, defaultCFlags)},
	} {
		for _, src := range lang.srcs {
			obj := filepath.Join(workDir, fmt.Sprintf("_x%d.o", len(cObjs)))
			cObjs = append(cObjs, obj)
			if err := cCompile(goenv, src, cc, lang.flags, obj); err != nil {
				return nil, err
			}
		}
	}
	return cObjs, nil
}

func combineFlags(lists ...[]string) []string {
	n := 0
	for _, list := range lists {
		n += len(list)
	}
	flags := make([]string, 0, n)
	for _, list := range lists {
		flags = append(flags, list...)
	}
	return flags
}

func cCompile(goenv *env, src, cc string, flags []string, out string) error {
	args := []string{cc}
	args = append(args, flags...)
	args = append(args, "-c", src, "-o", out)
	return goenv.runCommand(args)
}

func defaultCFlags(workDir, cc string) []string {
	var flags []string
	// Prefer -ffile-prefix-map, which also remaps __FILE__. Fall back to
	// -fdebug-prefix-map, or omit path remapping if neither is supported.
	for _, prefixMap := range []string{"-ffile-prefix-map", "-fdebug-prefix-map"} {
		if cCompilerSupportsFlag(workDir, cc, prefixMap+"=a=b") {
			flags = append(flags,
				prefixMap+"="+abs(".")+"=.",
				prefixMap+"="+workDir+"=.",
			)
			break
		}
	}
	goos := os.Getenv("GOOS")
	switch {
	case goos == "darwin" || goos == "ios":
		return flags
	default:
		return append(flags, "-pthread")
	}
}

func cCompilerSupportsFlag(workDir, cc, flag string) bool {
	out := os.DevNull
	// Some Windows compilers create a literal NUL file instead of using the
	// null device, causing cleanup failures. See golang.org/issue/36000.
	if runtime.GOOS == "windows" {
		f, err := os.CreateTemp(workDir, "")
		if err != nil {
			return false
		}
		f.Close()
		out = f.Name()
		defer os.Remove(out)
	}
	cmd := exec.Command(cc, flag, "-c", "-x", "c", "-", "-o", out)
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	output, _ := cmd.CombinedOutput()
	for _, diagnostic := range []string{"unrecognized", "unknown", "unrecognised", "is not supported", "not recognized", "unsupported"} {
		if bytes.Contains(output, []byte(diagnostic)) {
			return false
		}
	}
	return true
}

func defaultLdFlags() []string {
	goos := os.Getenv("GOOS")
	switch {
	case goos == "android":
		return []string{"-llog", "-ldl"}
	case goos == "darwin" || goos == "ios":
		return nil
	default:
		return []string{"-pthread"}
	}
}

// gatherSrcs copies or links files listed in srcs into dir. This is needed
// to effectively use -trimpath with generated sources. It's also needed by cgo.
//
// gatherSrcs returns the basenames of copied files in the directory.
func gatherSrcs(dir string, srcs []string) ([]string, error) {
	copiedBases := make([]string, len(srcs))
	for i, src := range srcs {
		base := filepath.Base(src)
		ext := filepath.Ext(base)
		stem := base[:len(base)-len(ext)]
		var err error
		for j := 1; j < 10000; j++ {
			if err = copyOrLinkFile(src, filepath.Join(dir, base)); err == nil {
				break
			} else if !os.IsExist(err) {
				return nil, err
			} else {
				base = fmt.Sprintf("%s_%d%s", stem, j, ext)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("could not find unique name for file %s", src)
		}
		copiedBases[i] = base
	}
	return copiedBases, nil
}

type cgoError []string

func (e cgoError) Error() string {
	b := &bytes.Buffer{}
	fmt.Fprint(b, "CC is not set and files need to be processed with cgo:\n")
	for _, f := range e {
		fmt.Fprintf(b, "\t%s\n", f)
	}
	fmt.Fprintf(b, "Ensure that 'cgo = True' is set and the C/C++ toolchain is configured.")
	return b.String()
}

func copyFile(inPath, outPath string) error {
	inFile, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer inFile.Close()
	outFile, err := os.OpenFile(outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0666)
	if err != nil {
		return err
	}
	defer outFile.Close()
	_, err = io.Copy(outFile, inFile)
	return err
}

func linkFile(inPath, outPath string) error {
	inPath, err := filepath.Abs(inPath)
	if err != nil {
		return err
	}
	return os.Symlink(inPath, outPath)
}

func copyOrLinkFile(inPath, outPath string) error {
	if runtime.GOOS == "windows" {
		return copyFile(inPath, outPath)
	} else {
		return linkFile(inPath, outPath)
	}
}

// quoteLdFlags joins flags into one string for cgo, which splits it again with
// its own copy of splitQuoted.
func quoteLdFlags(flags []string) string {
	escaper := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	quoted := make([]string, len(flags))
	for i, flag := range flags {
		quoted[i] = `"` + escaper.Replace(flag) + `"`
	}
	return strings.Join(quoted, " ")
}

func formatLdFlagsFileContent(flags string) string {
	useGCCFormat, _ := onVersionOrHigher(27)
	return formatArgForResponseFile(flags, useGCCFormat)
}

var patchVersionExp = regexp.MustCompile(`go1\.(\d+)(?:\.(\d+))?`)

// compilerUnquotesLdFlags reports whether the compiler of goVersion decodes the
// escapes that cgo writes in //go:cgo_ldflag directives. Before Go 1.26.11 and
// 1.27.4, the compiler only strips the outer quotes.
func compilerUnquotesLdFlags(goVersion string) (bool, error) {
	m := patchVersionExp.FindStringSubmatch(goVersion)
	if m == nil {
		return false, fmt.Errorf("match against Go version %q", goVersion)
	}
	minor, _ := strconv.Atoi(m[1])
	patch, _ := strconv.Atoi(m[2]) // 0 for versions such as go1.27rc1
	return minor > 27 || minor == 27 && patch >= 4 || minor == 26 && patch >= 11, nil
}

var ldFlagDirectiveExp = regexp.MustCompile(`(?m)^//go:cgo_ldflag .*$`)

// unescapeLdFlagDirectives turns the doubled backslashes in the //go:cgo_ldflag
// directives of a file generated by cgo back into single ones.
func unescapeLdFlagDirectives(path string) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	content = ldFlagDirectiveExp.ReplaceAllFunc(content, func(directive []byte) []byte {
		return bytes.ReplaceAll(directive, []byte(`\\`), []byte(`\`))
	})
	return os.WriteFile(path, content, 0666)
}
