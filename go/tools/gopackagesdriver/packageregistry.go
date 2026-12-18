// Copyright 2021 The Bazel Authors. All rights reserved.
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
	"fmt"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
)

type PackageRegistry struct {
	packagesByID map[string]*packages.Package
	stdlib       map[string]*packages.Package
	xtests       map[string]struct{}
	xtestByBase  map[string]string
}

func NewPackageRegistry(pkgs ...*FlatPackage) *PackageRegistry {
	pr := &PackageRegistry{
		packagesByID: map[string]*packages.Package{},
		stdlib:       map[string]*packages.Package{},
		xtests:       map[string]struct{}{},
		xtestByBase:  map[string]string{},
	}
	pr.Add(pkgs...)
	return pr
}

func (pr *PackageRegistry) Add(pkgs ...*FlatPackage) *PackageRegistry {
	for _, flatPkg := range pkgs {
		imports := make(map[string]*packages.Package)
		for impKey, imp := range flatPkg.Imports {
			imports[impKey] = &packages.Package{
				ID: imp,
			}
		}

		pkg := &packages.Package{
			ID:              flatPkg.ID,
			Name:            flatPkg.Name,
			PkgPath:         flatPkg.PkgPath,
			GoFiles:         flatPkg.GoFiles,
			CompiledGoFiles: flatPkg.CompiledGoFiles,
			OtherFiles:      flatPkg.OtherFiles,
			ExportFile:      flatPkg.ExportFile,
			Imports:         imports,
		}

		if len(pkg.CompiledGoFiles) <= 0 {
			pkg.CompiledGoFiles = pkg.GoFiles
		}

		pr.packagesByID[pkg.ID] = pkg

		if flatPkg.IsStdlib() {
			pr.stdlib[pkg.PkgPath] = pkg
		}
	}
	return pr
}

func (pr *PackageRegistry) resolvePaths(prf PathResolverFunc) {
	for _, pkg := range pr.packagesByID {
		ResolvePaths(pkg, prf)
	}
}

func (pr *PackageRegistry) filterFilesForBuildTags(overlays map[string][]byte) {
	for _, pkg := range pr.packagesByID {
		FilterFilesForBuildTags(pkg, overlays)
	}
}

// ResolveImports adds stdlib imports to packages. This is required because
// stdlib packages are not part of the JSON file exports as bazel is unaware of
// them.
func (pr *PackageRegistry) ResolveImports(overlays map[string][]byte) error {
	resolve := func(importPath string) *packages.Package {
		if pkg, ok := pr.stdlib[importPath]; ok {
			return pkg
		}

		return nil
	}

	ids := make([]string, 0, len(pr.packagesByID))
	for id := range pr.packagesByID {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	for _, id := range ids {
		pkg := pr.packagesByID[id]
		if err := ResolveImports(pkg, resolve, overlays); err != nil {
			return err
		}

		testPkg := MoveTestFiles(pkg, overlays)
		if testPkg != nil {
			synthID := testPkg.ID
			for i := 2; ; i++ {
				if _, exists := pr.packagesByID[synthID]; !exists {
					break
				}
				synthID = fmt.Sprintf("%s_%d", testPkg.ID, i)
			}
			testPkg.ID = synthID
			pr.packagesByID[testPkg.ID] = testPkg
			pr.xtests[testPkg.ID] = struct{}{}
			pr.xtestByBase[pkg.ID] = testPkg.ID
		}
	}

	return nil
}

func (pr *PackageRegistry) walk(acc map[string]*packages.Package, root string) {
	pkg := pr.packagesByID[root]

	if pkg == nil {
		return
	}

	acc[pkg.ID] = pkg
	for _, pkgI := range pkg.Imports {
		if _, ok := acc[pkgI.ID]; !ok {
			pr.walk(acc, pkgI.ID)
		}
	}
}

// MatchImportPaths maps import-path queries to package IDs already loaded
// in the registry. "/..." is a prefix match and skips stdlib packages; exact
// queries can match stdlib packages. file= and local-directory queries error
// because they need bazel query.
func (pr *PackageRegistry) MatchImportPaths(queries []string) ([]string, error) {
	ids := make([]string, 0, len(queries))
	seen := map[string]struct{}{}

	for _, query := range queries {
		if strings.HasPrefix(query, "file=") || isLocalPattern(query) {
			return nil, fmt.Errorf("query %q is not supported when answering from pkg.json files; use an import path", query)
		}

		var (
			exact  string
			prefix string
		)
		if strings.HasSuffix(query, "/...") {
			prefix = strings.TrimSuffix(query, "/...")
		} else {
			exact = query
		}

		matched := false
		for _, pkg := range pr.packagesByID {
			if prefix != "" {
				if _, isStdlib := pr.stdlib[pkg.PkgPath]; isStdlib {
					continue
				}
				if pkg.PkgPath != prefix && !strings.HasPrefix(pkg.PkgPath, prefix+"/") {
					continue
				}
			} else if pkg.PkgPath != exact {
				continue
			}
			matched = true
			if _, ok := seen[pkg.ID]; ok {
				continue
			}
			seen[pkg.ID] = struct{}{}
			ids = append(ids, pkg.ID)
		}
		if !matched {
			return nil, fmt.Errorf("found no packages matching import path %q", query)
		}
	}

	sort.Strings(ids)
	return ids, nil
}

func (pr *PackageRegistry) Match(labels []string) ([]string, []*packages.Package) {
	return pr.match(labels, true, true)
}

// MatchCanonicalIDs is like Match but does not prefix @ onto IDs.
// Use it when IDs already come from .pkg.json.
func (pr *PackageRegistry) MatchCanonicalIDs(ids []string, includeTests bool) ([]string, []*packages.Package) {
	return pr.match(ids, false, includeTests)
}

func (pr *PackageRegistry) match(labels []string, canonicalize, includeTests bool) ([]string, []*packages.Package) {
	roots := map[string]struct{}{}

	for _, label := range labels {
		// When packagesdriver is ran from rules go, rulesGoRepositoryName will just be @
		if canonicalize && !strings.HasPrefix(label, "@") {
			label = fmt.Sprintf("@%s", label)
		}
		if !includeTests {
			if _, ok := pr.xtests[label]; ok {
				continue
			}
		}

		if label == RulesGoStdlibLabel {
			// For stdlib, we need to append all the subpackages as roots
			// since RulesGoStdLibLabel doesn't actually show up in the stdlib pkg.json
			for _, pkg := range pr.stdlib {
				roots[pkg.ID] = struct{}{}
			}
		} else if _, ok := pr.packagesByID[label]; ok {
			roots[label] = struct{}{}
			// If an xtest package exists for this package add it to the roots
			if includeTests {
				if xtestID, ok := pr.xtestByBase[label]; ok {
					roots[xtestID] = struct{}{}
				}
			}
		} else {
			// Skip a package if we don't have .pkg.json for it.
			// This happens if 'bazel query' matches the target, but 'bazel build'
			// can't analyze it, for example, if target_compatible_with is set
			// with contraints not compatible with the host platform.
			continue
		}
	}

	walkedPackages := map[string]*packages.Package{}
	retRoots := make([]string, 0, len(roots))
	for rootPkg := range roots {
		retRoots = append(retRoots, rootPkg)
		pr.walk(walkedPackages, rootPkg)
	}
	sort.Strings(retRoots)

	retPkgs := make([]*packages.Package, 0, len(walkedPackages))
	for _, pkg := range walkedPackages {
		retPkgs = append(retPkgs, pkg)
	}
	sort.Slice(retPkgs, func(i, j int) bool {
		return retPkgs[i].ID < retPkgs[j].ID
	})

	return retRoots, retPkgs
}
