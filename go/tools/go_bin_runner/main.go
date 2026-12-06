package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

var GoBinRlocationPath = "not set"
var ConfigRlocationPath = "not set"

type bazelEnvVars struct {
	workspaceDir string
	workingDir   string
	binary       string
}

var bazelEnv = bazelEnvVars{
	workspaceDir: os.Getenv("BUILD_WORKSPACE_DIRECTORY"),
	workingDir:   os.Getenv("BUILD_WORKING_DIRECTORY"),
	binary:       os.Getenv("BAZEL"),
}

// Produced by gazelle's go_deps extension.
type Config struct {
	GoEnv     map[string]string `json:"go_env"`
	DepsFiles []string          `json:"dep_files"`
}

func main() {
	if err := run(os.Args, os.Stdin, os.Stdout, os.Stderr); err != nil {
		log.Fatal(err)
	}
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	goBin, err := runfiles.Rlocation(GoBinRlocationPath)
	if err != nil {
		return err
	}

	cfg, err := parseConfig()
	if err != nil {
		return err
	}

	env, err := getGoEnv(goBin, cfg)
	if err != nil {
		return err
	}

	hashesBefore, err := hashWorkspaceRelativeFiles(cfg.DepsFiles)
	if err != nil {
		return err
	}

	goArgs := append([]string{goBin}, args[1:]...)
	if err = runProcess(goArgs, env, stdin, stdout, stderr); err != nil {
		return err
	}

	if len(args) > 1 && args[1] == "get" {
		if err = markRequiresAsDirect(goBin, args[2:], stderr); err != nil {
			return err
		}
	}

	hashesAfter, err := hashWorkspaceRelativeFiles(cfg.DepsFiles)
	if err != nil {
		return err
	}

	diff := diffMaps(hashesBefore, hashesAfter)
	if len(diff) > 0 {
		bazel := bazelEnv.binary
		if bazel == "" {
			bazel = "bazel"
		}
		_, _ = fmt.Fprintf(stderr, "rules_go: Running '%s mod tidy' since %s changed...\n", bazel, strings.Join(diff, ", "))
		if err = runProcess([]string{bazel, "mod", "tidy"}, nil, nil, stdout, stderr); err != nil {
			return err
		}
	}
	return nil
}

func parseConfig() (Config, error) {
	var cfg *Config
	// Special value set when rules_go is loaded as a WORKSPACE repo, in which
	// the cfg file isn't available from Gazelle.
	if ConfigRlocationPath == "WORKSPACE" {
		return Config{}, nil
	}
	cfgJsonPath, err := runfiles.Rlocation(ConfigRlocationPath)
	if err != nil {
		return Config{}, err
	}
	cfgJson, err := os.ReadFile(cfgJsonPath)
	if err != nil {
		return Config{}, err
	}
	err = json.Unmarshal(cfgJson, &cfg)
	if err != nil {
		return Config{}, err
	}
	return *cfg, nil
}

func getGoEnv(goBin string, cfg Config) ([]string, error) {
	var env []string
	for k, v := range cfg.GoEnv {
		env = append(env, k+"="+v)
	}
	env = append(env, os.Environ()...)

	// The go binary lies at $GOROOT/bin/go.
	goRoot, err := filepath.Abs(filepath.Dir(filepath.Dir(goBin)))
	if err != nil {
		return nil, err
	}

	// Override GOROOT to point to the hermetic Go SDK.
	return append(env, "GOROOT="+goRoot), nil
}

// Make every explicitly specified module a direct dep by removing the
// "// indirect" comment. This results in the go_deps extension treating the
// new module as visible to the main module, without the user having to first
// add a reference in code and run `go mod tidy`.
// https://github.com/golang/go/issues/68593
func markRequiresAsDirect(goBin string, getArgs []string, stderr io.Writer) error {
	var pkgs []string
	for _, arg := range getArgs {
		if strings.HasPrefix(arg, "-") {
			// Skip flags.
			continue
		}
		pkgs = append(pkgs, strings.Split(arg, "@")[0])
	}

	// Run 'go mod edit -json' to get the list of requires.
	cmd := workspaceCommand([]string{goBin, "mod", "edit", "-json"}, nil)
	out, err := cmd.Output()
	if err != nil {
		return err
	}

	var modJson struct {
		Require []struct {
			Path     string
			Version  string
			Indirect bool
		}
	}
	if err = json.Unmarshal(out, &modJson); err != nil {
		return err
	}

	// Make every explicitly specified module a direct dep by dropping and
	// re-adding the require directive - this is the only way to remove the
	// indirect comment with go mod edit.
	// Note that we do not use golang.org/x/mod/modfile to edit the go.mod file
	// as this would cause @rules_go//go to fail if there is an issue with this
	// module dep such as a missing sum.
	var editArgs []string
	for _, require := range modJson.Require {
		if !require.Indirect {
			continue
		}
		for _, pkg := range pkgs {
			if strings.HasPrefix(pkg, require.Path) && (len(pkg) == len(require.Path) || pkg[len(require.Path)] == '/') {
				editArgs = append(editArgs, "-droprequire", require.Path, "-require", require.Path+"@"+require.Version)
				break
			}
		}
	}

	if len(editArgs) > 0 {
		_, _ = fmt.Fprintln(stderr, "rules_go: Marking requested modules as direct dependencies...")
		cmd = workspaceCommand(append([]string{goBin, "mod", "edit"}, editArgs...), nil)
		if err = cmd.Run(); err != nil {
			return err
		}
	}

	return nil
}

func hashWorkspaceRelativeFiles(relativePaths []string) (map[string]string, error) {
	hashes := make(map[string]string)
	for _, p := range relativePaths {
		h, err := hashFile(filepath.Join(bazelEnv.workspaceDir, p))
		if err != nil {
			return nil, err
		}
		hashes[p] = h
	}
	return hashes, nil
}

// diffMaps returns the keys that have different values in a and b.
func diffMaps(a, b map[string]string) []string {
	var diff []string
	for k, v := range a {
		if b[k] != v {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func workspaceCommand(args, env []string) *exec.Cmd {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = bazelEnv.workingDir
	if env == nil {
		env = cmd.Environ()
	} else {
		env = env[:len(env):len(env)]
	}
	// Use the Bazel-configured Go SDK for the command and its follow-ups.
	cmd.Env = append(env, "GOTOOLCHAIN=local")
	return cmd
}

func runProcess(args, env []string, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := workspaceCommand(args, env)
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if exitErr, ok := err.(*exec.ExitError); ok {
		os.Exit(exitErr.ExitCode())
	}
	return err
}
