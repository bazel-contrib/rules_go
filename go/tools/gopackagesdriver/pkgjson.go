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
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

// GOPACKAGESDRIVER_PKG_JSON_LIST is a file of .pkg.json paths (one per line).
// When set, the driver answers from those files and does not invoke Bazel.
var pkgJSONList = os.Getenv("GOPACKAGESDRIVER_PKG_JSON_LIST")

// runFromPkgJSON answers import-path queries from listed .pkg.json files.
// Relative list/.pkg.json paths and placeholders resolve against
// GOPACKAGESDRIVER_PKG_JSON_ROOT, falling back to cwd (execroot inside an action).
func runFromPkgJSON(listPath string, request *packages.DriverRequest, queries []string, out io.Writer) error {
	root := os.Getenv("GOPACKAGESDRIVER_PKG_JSON_ROOT")
	var err error
	if root == "" {
		root, err = os.Getwd()
	} else {
		root, err = filepath.Abs(root)
	}
	if err != nil {
		return err
	}
	if !filepath.IsAbs(listPath) {
		listPath = filepath.Join(root, listPath)
	}
	jsonFiles, err := readLines(listPath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", listPath, err)
	}
	for i, f := range jsonFiles {
		if !filepath.IsAbs(f) {
			jsonFiles[i] = filepath.Join(root, f)
		}
	}
	resolve := func(p string) string {
		if p == "" {
			return ""
		}
		for _, placeholder := range []string{"__BAZEL_EXECROOT__", "__BAZEL_WORKSPACE__", "__BAZEL_OUTPUT_BASE__"} {
			p = strings.Replace(p, placeholder, root, 1)
		}
		return filepath.Clean(filepath.FromSlash(p))
	}
	driver, err := newJSONPackagesDriver(jsonFiles, resolve, request.Overlay, true)
	if err != nil {
		return err
	}
	ids, err := driver.registry.MatchImportPaths(queries)
	if err != nil {
		return err
	}
	resp := driver.GetResponseFromIDs(ids, request.Tests)
	return json.NewEncoder(out).Encode(resp)
}

func verifyPackageFiles(pr *PackageRegistry, overlays map[string][]byte) error {
	ids := make([]string, 0, len(pr.packagesByID))
	for id := range pr.packagesByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		pkg := pr.packagesByID[id]
		for _, f := range pkg.GoFiles {
			if err := checkInputFile(id, "GoFiles", f, overlays); err != nil {
				return err
			}
		}
		for _, f := range pkg.CompiledGoFiles {
			if err := checkInputFile(id, "CompiledGoFiles", f, overlays); err != nil {
				return err
			}
		}
		if pkg.ExportFile != "" {
			if err := checkInputFile(id, "ExportFile", pkg.ExportFile, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkInputFile(pkgID, field, path string, overlays map[string][]byte) error {
	if _, ok := overlays[path]; ok {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("missing %s file %q for package %s: %w", field, path, pkgID, err)
	}
	return nil
}

func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return lines, nil
}
