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
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"sort"
	"strconv"
	"strings"
)

// godebugInfo is the part of an internal/godebugs.Info that determines the
// default value of a GODEBUG setting.
type godebugInfo struct {
	Name    string
	Changed int    // minor version when the default changed; 21 means Go 1.21
	Old     string // value that restores the behavior prior to Changed
}

// readGodebugTable parses internal/godebugs.All from the table.go file of the
// SDK that links the binary. The table can't be imported by the builder, and
// it has to match the SDK rather than the Go version the builder was built
// with.
func readGodebugTable(path string) ([]godebugInfo, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if len(vs.Names) != 1 || vs.Names[0].Name != "All" || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				return nil, fmt.Errorf("%s: godebugs.All is not a composite literal", path)
			}
			return parseGodebugInfos(fset, lit)
		}
	}
	return nil, fmt.Errorf("%s: godebugs.All not found", path)
}

func parseGodebugInfos(fset *token.FileSet, lit *ast.CompositeLit) ([]godebugInfo, error) {
	var infos []godebugInfo
	for _, elt := range lit.Elts {
		entry, ok := elt.(*ast.CompositeLit)
		if !ok {
			return nil, fmt.Errorf("%s: unexpected godebugs.All entry", fset.Position(elt.Pos()))
		}
		var info godebugInfo
		for _, field := range entry.Elts {
			kv, ok := field.(*ast.KeyValueExpr)
			if !ok {
				return nil, fmt.Errorf("%s: unexpected godebugs.Info field", fset.Position(field.Pos()))
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			value, ok := kv.Value.(*ast.BasicLit)
			if !ok {
				// Boolean fields such as Opaque don't affect the default.
				continue
			}
			var err error
			switch key.Name {
			case "Name":
				info.Name, err = strconv.Unquote(value.Value)
			case "Old":
				info.Old, err = strconv.Unquote(value.Value)
			case "Changed":
				info.Changed, err = strconv.Atoi(value.Value)
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %v", fset.Position(value.Pos()), err)
			}
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// defaultGODEBUG returns the default GODEBUG of a binary the way
// cmd/go/internal/load.defaultGODEBUG computes it for a main package: the
// settings whose default changed after goVersion, the language version of the
// main module, get their old value, and the godebug directives of the main
// module's go.mod or go.work file override them. goVersion is empty if the
// build has no main module, in which case only the directives and fips apply.
func defaultGODEBUG(table []godebugInfo, goVersion string, directives []string, fips bool) (string, error) {
	var m map[string]string
	if fips {
		m = map[string]string{"fips140": "on"}
	}
	for _, d := range directives {
		k, v, ok := strings.Cut(d, "=")
		if !ok {
			return "", fmt.Errorf("invalid godebug directive %q: missing key=value", d)
		}
		if m == nil {
			m = make(map[string]string)
		}
		m[k] = v
	}
	if v, ok := m["default"]; ok {
		delete(m, "default")
		goVersion = strings.TrimPrefix(v, "go")
	}

	if defaults := godebugForGoVersion(table, goVersion); defaults != nil {
		for k, v := range m {
			defaults[k] = v
		}
		m = defaults
	}

	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		if b.Len() > 0 {
			b.WriteString(",")
		}
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(m[k])
	}
	return b.String(), nil
}

// godebugForGoVersion mirrors cmd/go/internal/load.godebugForGoVersion.
func godebugForGoVersion(table []godebugInfo, v string) map[string]string {
	if strings.Count(v, ".") >= 2 {
		i := strings.Index(v, ".")
		j := i + 1 + strings.Index(v[i+1:], ".")
		v = v[:j]
	}

	if !strings.HasPrefix(v, "1.") {
		return nil
	}
	n, err := strconv.Atoi(v[len("1."):])
	if err != nil {
		return nil
	}

	def := make(map[string]string)
	for _, info := range table {
		if n < info.Changed {
			def[info.Name] = info.Old
		}
	}
	return def
}
