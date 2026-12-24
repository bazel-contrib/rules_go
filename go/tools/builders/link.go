// Copyright 2017 The Bazel Authors. All rights reserved.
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

// link combines the results of a compile step using "go tool link". It is invoked by the
// Go rules as an action.
package main

import (
	"bufio"
	"bytes"
	"flag"
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

func link(args []string) error {
	// Parse arguments.
	args, _, err := expandParamsFiles(args)
	if err != nil {
		return err
	}
	builderArgs, toolArgs := splitArgs(args)
	stamps := multiFlag{}
	xdefs := multiFlag{}
	packageMetadataFiles := multiFlag{}
	importsFiles := multiFlag{}
	godebugs := multiFlag{}
	godebugDirectiveFiles := multiFlag{}
	archives := archiveMultiFlag{}
	flags := flag.NewFlagSet("link", flag.ExitOnError)
	goenv := envFlags(flags)
	main := flags.String("main", "", "Path to the main archive.")
	// The main package path populates runtime/debug.BuildInfo.Path. For example,
	// "golang.org/x/tools/cmd/stringer" identifies the executable package.
	mainPackagePath := flags.String("main_package_path", "", "Import path of the main package.")
	// The main module metadata flag instead names a package metadata JSON file,
	// for example "bazel-out/.../package-metadata.json". A PURL such as
	// "pkg:golang/golang.org/x/tools@v0.34.0" in that file populates
	// BuildInfo.Main as golang.org/x/tools@v0.34.0. The package and module paths
	// differ when the executable package is below the module root.
	mainModuleMetadata := flags.String("main_module_metadata", "", "Path to the main module's package_metadata JSON file.")
	mainImportsPath := flags.String("main_imports", "", "Path to the main archive's own imports manifest.")
	race := flags.Bool("race", false, "Whether race instrumentation is enabled.")
	msan := flags.Bool("msan", false, "Whether memory sanitizer instrumentation is enabled.")
	cover := flags.Bool("cover", false, "Whether coverage instrumentation is enabled.")
	packagePath := flags.String("p", "", "Package path of the main archive.")
	outFile := flags.String("o", "", "Path to output file.")
	flags.Var(&archives, "arc", "Label, package path, and file name of a dependency, separated by '='")
	flags.Var(&packageMetadataFiles, "package_metadata", "Package path and path of a package_metadata JSON file, separated by '=' (repeated).")
	flags.Var(&importsFiles, "imports", "Package path and path of an imports manifest, separated by '=' (repeated).")
	packageList := flags.String("package_list", "", "The file containing the list of standard library packages")
	buildmode := flags.String("buildmode", "", "Build mode used.")
	flags.Var(&xdefs, "X", "A string variable to replace in the linked binary (repeated).")
	flags.Var(&stamps, "stamp", "The name of a file with stamping values.")
	// As with the go command, the main module's language version and godebug
	// lines and the //go:debug directives of the main package determine the
	// binary's default GODEBUG. The SDK's internal/godebugs table says which
	// settings exist and which of them changed after that version.
	godebugTablePath := flags.String("godebug_table", "", "Path to the SDK's src/internal/godebugs/table.go.")
	godebugGoVersion := flags.String("godebug_go_version", "", "The go version of the main module's go.mod or go.work file.")
	flags.Var(&godebugs, "godebug", "A key=value godebug line of the main module (repeated).")
	flags.Var(&godebugDirectiveFiles, "godebug_directives", "A file with the //go:debug directives of the main package or a package under test (repeated, in order of precedence).")
	if err := flags.Parse(builderArgs); err != nil {
		return err
	}
	if err := goenv.checkFlagsAndSetGoroot(); err != nil {
		return err
	}
	go123OrLater, err := onVersion(23)
	if err != nil {
		return err
	}

	// On Windows, take the absolute path of the output file and main file.
	// This is needed on Windows because the relative path is frequently too long.
	// os.Open on Windows converts absolute paths to some other path format with
	// longer length limits. Absolute paths do not work on macOS for .dylib
	// outputs because they get baked in as the "install path".
	if runtime.GOOS != "darwin" && runtime.GOOS != "ios" {
		*outFile = abs(*outFile)
	}
	*main = abs(*main)

	// If we were given any stamp value files, read and parse them
	stampMap := map[string]string{}
	for _, stampfile := range stamps {
		stampbuf, err := os.ReadFile(stampfile)
		if err != nil {
			return fmt.Errorf("Failed reading stamp file %s: %v", stampfile, err)
		}
		scanner := bufio.NewScanner(bytes.NewReader(stampbuf))
		for scanner.Scan() {
			line := strings.SplitN(scanner.Text(), " ", 2)
			switch len(line) {
			case 0:
				// Nothing to do here
			case 1:
				// Map to the empty string
				stampMap[line[0]] = ""
			case 2:
				// Key and value
				stampMap[line[0]] = line[1]
			}
		}
	}

	// cmd/go defaults a GOFIPS140 binary to GODEBUG=fips140=on. Do the same
	// here, since the linker is invoked directly.
	fips := os.Getenv("GOFIPS140") != "" && os.Getenv("GOFIPS140") != "off"
	godebugDefault := ""
	if *godebugTablePath != "" {
		table, err := readGodebugTable(*godebugTablePath)
		if err != nil {
			return err
		}
		var directives []godebugDirective
		for _, path := range godebugDirectiveFiles {
			d, err := readGodebugDirectives(path)
			if err != nil {
				return err
			}
			directives = append(directives, d...)
		}
		godebugDefault, err = defaultGODEBUG(table, goverLocal(runtime.Version()), *godebugGoVersion, godebugs, directives, fips)
		if err != nil {
			return err
		}
	} else if fips {
		// SDKs without a table, which only exist with a custom BUILD file
		// for Go 1.24 and later, still get the GOFIPS140 default.
		godebugDefault = "fips140=on"
	}

	// Build an importcfg file.
	modinfo := ""
	if shouldEmitBuildInfo(*buildmode) {
		modules, err := reachableModules(*mainImportsPath, packageMetadataFiles, importsFiles)
		if err != nil {
			return err
		}
		mainModule := moduleInfo{}
		if *mainModuleMetadata != "" {
			mainModules, err := modulesFromPackageMetadataFiles([]string{*mainModuleMetadata})
			if err != nil {
				return err
			}
			if len(mainModules) > 0 {
				mainModule = mainModules[0]
			}
		}
		modinfo = modInfoData(
			*mainPackagePath,
			mainModule,
			withDefaultGODEBUG(buildInfoSettings(*buildmode, build.Default.BuildTags, *race, *msan, *cover, go123OrLater), godebugDefault),
			modules,
		)
	}
	importcfgName, err := buildImportcfgFileForLink(archives, *packageList, goenv.installSuffix, filepath.Dir(*outFile), modinfo)
	if err != nil {
		return err
	}
	if !goenv.shouldPreserveWorkDir {
		defer os.Remove(importcfgName)
	}

	// generate any additional link options we need
	goargs := goenv.goTool("link")
	goargs = append(goargs, "-importcfg", importcfgName)

	parseXdef := func(xdef string) (pkg, name, value string, err error) {
		eq := strings.IndexByte(xdef, '=')
		if eq < 0 {
			return "", "", "", fmt.Errorf("-X flag does not contain '=': %s", xdef)
		}
		dot := strings.LastIndexByte(xdef[:eq], '.')
		if dot < 0 {
			return "", "", "", fmt.Errorf("-X flag does not contain '.': %s", xdef)
		}
		pkg, name, value = xdef[:dot], xdef[dot+1:eq], xdef[eq+1:]
		if pkg == *packagePath {
			pkg = "main"
		}
		return pkg, name, value, nil
	}
	// The linker keeps only the last -X for a symbol, so the default GODEBUG
	// comes first: a value set through x_defs or gc_linkopts replaces it, as
	// -ldflags=-X does with the go command. fips140=on is added to such a
	// value rather than set separately.
	if godebugDefault != "" {
		goargs = append(goargs, "-X", "runtime.godebugDefault="+godebugDefault)
	}
	for _, xdef := range xdefs {
		pkg, name, value, err := parseXdef(xdef)
		if err != nil {
			return err
		}
		var missingKey bool
		value = regexp.MustCompile(`\{.+?\}`).ReplaceAllStringFunc(value, func(key string) string {
			if value, ok := stampMap[key[1:len(key)-1]]; ok {
				return value
			}
			missingKey = true
			return key
		})
		if !missingKey {
			if fips && pkg == "runtime" && name == "godebugDefault" {
				value += ",fips140=on"
			}
			goargs = append(goargs, "-X", fmt.Sprintf("%s.%s=%s", pkg, name, value))
		}
	}
	if fips {
		addFIPSGodebugDefault(toolArgs)
	}

	// Appended before toolArgs, so a -buildid in gc_linkopts still takes precedence.
	contentBuildID := *buildmode != "c-archive" && hasContentBuildID(os.Getenv("GOOS"))
	if contentBuildID {
		goargs = append(goargs, "-buildid="+buildIDPlaceholder)
	} else {
		goargs = append(goargs, "-buildid=redacted")
	}

	if *buildmode != "" {
		goargs = append(goargs, "-buildmode", *buildmode)
	}
	goargs = append(goargs, "-o", *outFile)

	// substitute `builder cc` for the linker with a symlink to builder called `builder-cc`.
	// unfortunately we can't just set an environment variable to `builder cc` because
	// in `go tool link` the `linkerFlagSupported` [1][2] call sites used to determine
	// if a linker supports various flags all appear to use the first arg after splitting
	// so the `cc` would be left off of `builder cc`
	//
	//    [1]: https://cs.opensource.google/go/go/+/ad7f736d8f51ea03166b698256385c869968ae3e:src/cmd/link/internal/ld/lib.go;l=1739
	//    [2]: https://cs.opensource.google/go/go/+/master:src/cmd/link/internal/ld/lib.go;drc=c6531fae589cf3f9475f3567a5beffb4336fe1d6;l=1429?q=linkerFlagSupported&ss=go%2Fgo
	linkerCleanup, err := absCCLinker(toolArgs)
	if err != nil {
		return err
	}
	defer linkerCleanup()
	// add in the unprocess pass through options
	goargs = append(goargs, toolArgs...)
	goargs = append(goargs, *main)

	if go123OrLater {
		// Explicitly set GOROOT to a dummy value when running linker.
		// This ensures that the GOROOT written into the binary
		// is constant and thus builds are reproducible.
		oldroot := os.Getenv("GOROOT")
		os.Setenv("GOROOT", "GOROOT")
		defer os.Setenv("GOROOT", oldroot)
	}
	if err := goenv.runCommand(goargs); err != nil {
		return err
	}

	if contentBuildID {
		if err := setContentBuildID(*outFile); err != nil {
			return fmt.Errorf("error setting build ID: %v", err)
		}
	}

	if *buildmode == "c-archive" {
		if err := stripArMetadata(*outFile); err != nil {
			return fmt.Errorf("error stripping archive metadata: %v", err)
		}
	}

	return nil
}

func onVersion(version int) (bool, error) {
	v := runtime.Version()
	m := versionExp.FindStringSubmatch(v)
	if len(m) != 2 {
		return false, fmt.Errorf("failed to match against Go version %q", v)
	}
	mvStr := m[1]
	mv, err := strconv.Atoi(mvStr)
	if err != nil {
		return false, fmt.Errorf("convert minor version %q to int: %w", mvStr, err)
	}

	return mv >= version, nil
}
