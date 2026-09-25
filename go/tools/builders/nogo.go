package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func nogo(args []string) error {
	// Parse arguments.
	args, _, err := expandParamsFiles(args)
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("GoNogo", flag.ExitOnError)
	goenv := envFlags(fs)
	var unfilteredSrcs, ignoreSrcs, recompileInternalDeps multiFlag
	var deps archiveMultiFlag
	factsByArchive := make(map[string]string)
	var importPath, packagePath, nogoPath, packageListPath, goVersion string
	var testFilter string
	var outFactsPath, outPath string
	var stdlibExport string
	var factsOnly bool
	fs.Var(&unfilteredSrcs, "src", ".go, .c, .cc, .m, .mm, .s, or .S file to be filtered and checked")
	fs.Var(&ignoreSrcs, "ignore_src", ".go, .c, .cc, .m, .mm, .s, or .S file to be filtered and checked, but with its diagnostics ignored")
	fs.Var(&deps, "arc", "Import path, package path, and file name of a direct dependency, separated by '='")
	fs.Func("facts", "A dependency's compiler export and nogo facts files, separated by '='", func(value string) error {
		exportFile, factsFile, ok := strings.Cut(value, "=")
		if !ok || exportFile == "" || factsFile == "" {
			return fmt.Errorf("badly formed -facts flag: %q", value)
		}
		factsByArchive[abs(exportFile)] = abs(factsFile)
		return nil
	})
	fs.BoolVar(&factsOnly, "facts_only", false, "If true, only nogo facts are emitted, no nogo checks are run")
	fs.StringVar(&importPath, "importpath", "", "The import path of the package being compiled. Not passed to the compiler, but may be displayed in debug data.")
	fs.StringVar(&packagePath, "p", "", "The package path (importmap) of the package being compiled")
	fs.StringVar(&packageListPath, "package_list", "", "The file containing the list of standard library packages")
	fs.Var(&recompileInternalDeps, "recompile_internal_deps", "The import path of the direct dependencies that needs to be recompiled.")
	fs.StringVar(&stdlibExport, "stdlib_export", "", "Standard-library go list -export directory")
	fs.StringVar(&testFilter, "testfilter", "off", "Controls test package filtering")
	fs.StringVar(&nogoPath, "nogo", "", "The nogo binary")
	fs.StringVar(&goVersion, "go_version", "", "The SDK Go version to forward to nogo, without the leading 'go' prefix (for example 1.24.3).")
	fs.StringVar(&outFactsPath, "out_facts", "", "The file to emit serialized nogo facts to")
	fs.StringVar(&outPath, "out", "", "The path of the directory to emit logs and fixes into")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := goenv.checkFlagsAndSetGoroot(); err != nil {
		return err
	}
	if importPath == "" {
		importPath = packagePath
	}
	if packagePath == "" {
		packagePath = importPath
	}

	// Filter sources.
	srcs, err := filterAndSplitFiles(append(unfilteredSrcs, ignoreSrcs...))
	if err != nil {
		return err
	}

	err = applyTestFilter(testFilter, &srcs)
	if err != nil {
		return err
	}

	var goSrcs []string
	haveCgo := false
	for _, src := range srcs.goSrcs {
		if src.isCgo {
			haveCgo = true
		} else {
			goSrcs = append(goSrcs, src.filename)
		}
	}

	workDir, cleanup, err := goenv.workDir()
	if err != nil {
		return err
	}
	defer cleanup()

	// Only source imports participate in strict-deps checking. The cgo-generated
	// sources are included above, and analysis never sees coverage rewriting.
	imports, err := checkImports(srcs.goSrcs, deps, packageListPath, importPath, recompileInternalDeps)
	if err != nil {
		return err
	}
	if os.Getenv("CGO_ENABLED") == "1" && haveCgo {
		imports["runtime/cgo"] = nil
		imports["syscall"] = nil
		imports["unsafe"] = nil
	}
	var paths []string
	for path := range imports {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var cfg bytes.Buffer
	selectedFacts := make(map[string]string)
	for _, path := range paths {
		if arc := imports[path]; arc != nil {
			if path != arc.packagePath {
				fmt.Fprintf(&cfg, "importmap %s=%s\n", path, arc.packagePath)
			}
			fmt.Fprintf(&cfg, "packagefile %s=%s\n", arc.packagePath, arc.file)
			// Bind facts to the same archive as the type import, not to
			// another declared dependency with the same canonical path.
			selectedFacts[arc.packagePath] = factsByArchive[arc.file]
		} else {
			fmt.Fprintf(&cfg, "packagefile %s=%s\n", path, filepath.Join(stdlibExport, filepath.FromSlash(path)+".x"))
			delete(selectedFacts, path)
		}
	}
	importcfgPath := filepath.Join(workDir, "nogo.importcfg")
	if err := os.WriteFile(importcfgPath, cfg.Bytes(), 0o666); err != nil {
		return err
	}

	var otherFiles []string
	for _, files := range [][]fileInfo{srcs.cSrcs, srcs.cxxSrcs, srcs.objcSrcs, srcs.objcxxSrcs, srcs.sSrcs, srcs.hSrcs, srcs.sysoSrcs} {
		for _, file := range files {
			otherFiles = append(otherFiles, file.filename)
		}
	}
	return runNogo(workDir, nogoPath, goSrcs, otherFiles, ignoreSrcs, selectedFacts, factsOnly, packagePath, importcfgPath, goVersion, outFactsPath, outPath)
}

func runNogo(workDir string, nogoPath string, srcs, otherFiles, ignores []string, facts map[string]string, factsOnly bool, packagePath, importcfgPath, goVersion, outFactsPath, outDirPath string) error {
	if len(srcs) == 0 {
		// emit_compilepkg expects a nogo facts file, even if it's empty.
		err := os.WriteFile(outFactsPath, nil, 0o666)
		if err != nil {
			return fmt.Errorf("error writing empty nogo facts file: %v", err)
		}
		return nil
	}

	args := []string{nogoPath}
	args = append(args, "-p", packagePath)
	args = append(args, "-fix_dir", outDirPath)
	args = append(args, "-importcfg", importcfgPath)
	if goVersion != "" {
		args = append(args, "-go_version", goVersion)
	}
	var factArgs []string
	for path, file := range facts {
		if file != "" {
			factArgs = append(factArgs, path+"="+file)
		}
	}
	sort.Strings(factArgs)
	for _, fact := range factArgs {
		args = append(args, "-fact", fact)
	}
	if factsOnly {
		args = append(args, "-facts_only")
	}
	args = append(args, "-x", outFactsPath)
	for _, ignore := range ignores {
		args = append(args, "-ignore", ignore)
	}
	for _, file := range otherFiles {
		args = append(args, "-other_file", file)
	}
	args = append(args, srcs...)

	paramsFile := filepath.Join(workDir, "nogo.param")
	if err := writeParamsFile(paramsFile, args[1:]); err != nil {
		return fmt.Errorf("error writing nogo params file: %v", err)
	}

	cmd := exec.Command(args[0], "-param="+paramsFile)
	out := &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = out, out
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		if !exitErr.Exited() {
			cmdLine := strings.Join(args, " ")
			return fmt.Errorf("nogo command '%s' exited unexpectedly: %s", cmdLine, exitErr.String())
		}
		prettyOut := relativizePaths(out.Bytes())
		if exitErr.ExitCode() != nogoViolation {
			return errors.New(string(prettyOut))
		}
		outLog, err := os.Create(filepath.Join(outDirPath, nogoLogBasename))
		if err != nil {
			return fmt.Errorf("error creating nogo log file: %v", err)
		}
		defer outLog.Close()
		_, err = outLog.Write(prettyOut)
		if err != nil {
			return fmt.Errorf("error writing nogo log file: %v", err)
		}
		// Do not fail the action if nogo has findings so that facts are
		// still available for downstream targets.
		return nil
	}
	return err
}
