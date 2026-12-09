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
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/build/constraint"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// filterTags writes those of the given build tags that can influence which of
// the given source files are selected by build constraints to a file, one tag
// per line. All other tags can be dropped when compiling the package without
// changing the result, which keeps the compile action's key independent of
// them.
func filterTags(args []string) error {
	args, _, err := expandParamsFiles(args)
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("GoFilterTags", flag.ExitOnError)
	var srcs multiFlag
	var tags, outPath string
	fs.Var(&srcs, "src", "A source file whose build constraints are taken into account. May be repeated.")
	fs.StringVar(&tags, "tags", "", "Comma-separated list of build tags considered true.")
	fs.StringVar(&outPath, "o", "", "The file to write the relevant build tags to.")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if outPath == "" {
		return errors.New("-o was not set")
	}

	relevant, err := relevantTags(strings.Split(tags, ","), srcs)
	if err != nil {
		return err
	}
	var out bytes.Buffer
	for _, tag := range relevant {
		out.WriteString(tag)
		out.WriteByte('\n')
	}
	return os.WriteFile(outPath, out.Bytes(), 0o666)
}

// relevantTags returns the sorted and deduplicated subset of tags that are
// referenced by the build constraints or the names of any of the given files.
//
// Since go/build only checks whether a tag is listed in
// build.Context.BuildTags when it occurs in a file's build constraints or
// name, selecting files with the returned subset yields the same result as
// selecting them with all tags.
func relevantTags(tags []string, files []string) ([]string, error) {
	referenced := make(map[string]bool)
	for _, file := range files {
		if err := collectReferencedTags(file, referenced); err != nil {
			return nil, err
		}
	}
	seen := make(map[string]bool)
	var relevant []string
	for _, tag := range tags {
		if referenced[tag] && !seen[tag] {
			seen[tag] = true
			relevant = append(relevant, tag)
		}
	}
	sort.Strings(relevant)
	return relevant, nil
}

// collectReferencedTags adds every tag that go/build may consult when
// matching the file at path to tags. This is a superset of what go/build
// records in Package.AllTags: it doesn't depend on the target platform and
// doesn't stop at the first constraint that excludes the file.
func collectReferencedTags(path string, tags map[string]bool) error {
	base := filepath.Base(path)
	collectFileNameTags(base, tags)
	if strings.EqualFold(filepath.Ext(base), ".syso") {
		// go/build doesn't read binary files.
		return nil
	}

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	// Build constraints are only recognized in the leading run of comments
	// and blank lines, which readComments returns. A syntax error only means
	// that it stopped at non-comment text, which ends that run.
	header, err := readComments(f)
	if err != nil && err != errSyntax {
		return fmt.Errorf("reading %s: %v", path, err)
	}
	for len(header) > 0 {
		var line []byte
		if i := bytes.IndexByte(header, '\n'); i >= 0 {
			line, header = header[:i], header[i+1:]
		} else {
			line, header = header, nil
		}
		line = bytes.TrimSpace(line)
		if !bytes.HasPrefix(line, []byte("//")) {
			continue
		}
		// Parse rejects comments that aren't well-formed //go:build or
		// // +build lines. go/build ignores these as well, except for
		// malformed //go:build lines, which it reports as an error
		// regardless of the tags.
		expr, err := constraint.Parse(string(line))
		if err != nil {
			continue
		}
		collectExprTags(expr, tags)
	}
	return nil
}

// collectFileNameTags adds the tags that go/build may consult when matching
// a file name of the form name_$GOOS_$GOARCH_test.ext against the build
// context, which happens if the trailing components are a known GOOS or
// GOARCH. Since tags listed in build.Context.BuildTags also satisfy these
// implicit constraints, both components are added regardless of whether
// they are known, which keeps this independent of the list of known ports.
func collectFileNameTags(base string, tags map[string]bool) {
	name, _, _ := strings.Cut(base, ".")
	i := strings.Index(name, "_")
	if i < 0 {
		return
	}
	parts := strings.Split(name[i+1:], "_")
	if n := len(parts); parts[n-1] == "test" {
		parts = parts[:n-1]
	}
	if n := len(parts); n > 2 {
		parts = parts[n-2:]
	}
	for _, part := range parts {
		if part != "" {
			tags[part] = true
		}
	}
}

func collectExprTags(expr constraint.Expr, tags map[string]bool) {
	switch expr := expr.(type) {
	case *constraint.TagExpr:
		tags[expr.Tag] = true
		if expr.Tag == "boringcrypto" {
			// go/build matches boringcrypto as goexperiment.boringcrypto.
			tags["goexperiment.boringcrypto"] = true
		}
	case *constraint.NotExpr:
		collectExprTags(expr.X, tags)
	case *constraint.AndExpr:
		collectExprTags(expr.X, tags)
		collectExprTags(expr.Y, tags)
	case *constraint.OrExpr:
		collectExprTags(expr.X, tags)
		collectExprTags(expr.Y, tags)
	}
}
