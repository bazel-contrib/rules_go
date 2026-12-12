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
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// This file mirrors how the go command computes the default GODEBUG of a main
// package (cmd/go/internal/load/godebug.go) and validates godebug settings
// (cmd/go/internal/modload.CheckGodebug).

// godebugTable is the part of the SDK's internal/godebugs package that
// determines the default GODEBUG and which settings are valid.
type godebugTable struct {
	all     []godebugInfo
	removed []removedGodebugInfo
}

// godebugInfo is the part of an internal/godebugs.Info that determines the
// default value of a GODEBUG setting.
type godebugInfo struct {
	Name    string
	Changed int    // minor version when the default changed; 21 means Go 1.21
	Old     string // value that restores the behavior prior to Changed
}

// removedGodebugInfo is an internal/godebugs.RemovedInfo with its Old
// predicate evaluated to the values it accepts.
type removedGodebugInfo struct {
	Name    string
	Removed int
	// Old lists the values for which RemovedInfo.Old reports true. It is nil
	// if the predicate couldn't be evaluated, in which case no value is
	// rejected.
	Old []string
}

// readGodebugTable parses internal/godebugs.All and internal/godebugs.Removed
// from the table.go file of the SDK that links the binary. The builder can't
// import the package, and the table has to match the SDK rather than the
// version of Go the builder was built with.
func readGodebugTable(path string) (*godebugTable, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	funcs := make(map[string]*ast.FuncDecl)
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
			funcs[fn.Name.Name] = fn
		}
	}
	var table godebugTable
	foundAll := false
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			if len(vs.Names) != 1 || len(vs.Values) != 1 {
				continue
			}
			lit, ok := vs.Values[0].(*ast.CompositeLit)
			if !ok {
				continue
			}
			switch vs.Names[0].Name {
			case "All":
				if table.all, err = parseGodebugInfos(fset, lit); err != nil {
					return nil, err
				}
				foundAll = true
			case "Removed":
				if table.removed, err = parseRemovedGodebugInfos(fset, lit, funcs); err != nil {
					return nil, err
				}
			}
		}
	}
	if !foundAll {
		return nil, fmt.Errorf("%s: godebugs.All not found", path)
	}
	return &table, nil
}

// forEachField calls fn with the name and value of each field of each entry
// of a slice literal of structs.
func forEachField(fset *token.FileSet, lit *ast.CompositeLit, fn func(entry int, key string, value ast.Expr) error) error {
	for i, elt := range lit.Elts {
		entry, ok := elt.(*ast.CompositeLit)
		if !ok {
			return fmt.Errorf("%s: unexpected godebugs table entry", fset.Position(elt.Pos()))
		}
		for _, field := range entry.Elts {
			kv, ok := field.(*ast.KeyValueExpr)
			if !ok {
				return fmt.Errorf("%s: unexpected godebugs table field", fset.Position(field.Pos()))
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			if err := fn(i, key.Name, kv.Value); err != nil {
				return fmt.Errorf("%s: %v", fset.Position(kv.Value.Pos()), err)
			}
		}
	}
	return nil
}

func parseGodebugInfos(fset *token.FileSet, lit *ast.CompositeLit) ([]godebugInfo, error) {
	infos := make([]godebugInfo, len(lit.Elts))
	err := forEachField(fset, lit, func(i int, key string, value ast.Expr) error {
		var err error
		switch key {
		case "Name":
			infos[i].Name, err = stringLit(value)
		case "Old":
			infos[i].Old, err = stringLit(value)
		case "Changed":
			infos[i].Changed, err = intLit(value)
		}
		return err
	})
	return infos, err
}

func parseRemovedGodebugInfos(fset *token.FileSet, lit *ast.CompositeLit, funcs map[string]*ast.FuncDecl) ([]removedGodebugInfo, error) {
	infos := make([]removedGodebugInfo, len(lit.Elts))
	err := forEachField(fset, lit, func(i int, key string, value ast.Expr) error {
		var err error
		switch key {
		case "Name":
			infos[i].Name, err = stringLit(value)
		case "Removed":
			infos[i].Removed, err = intLit(value)
		case "Old":
			infos[i].Old = oldValues(value, funcs)
		}
		return err
	})
	return infos, err
}

// oldValues evaluates a RemovedInfo.Old predicate such as one, zero or
// func(s string) bool { return s == "1" || s == "2" } to the values it
// accepts, or returns nil if the predicate has a different form.
func oldValues(pred ast.Expr, funcs map[string]*ast.FuncDecl) []string {
	var fnType *ast.FuncType
	var body *ast.BlockStmt
	switch pred := pred.(type) {
	case *ast.Ident:
		fn := funcs[pred.Name]
		if fn == nil {
			return nil
		}
		fnType, body = fn.Type, fn.Body
	case *ast.FuncLit:
		fnType, body = pred.Type, pred.Body
	default:
		return nil
	}
	if body == nil || len(body.List) != 1 || len(fnType.Params.List) != 1 || len(fnType.Params.List[0].Names) != 1 {
		return nil
	}
	ret, ok := body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil
	}
	param := fnType.Params.List[0].Names[0].Name
	var values []string
	var collect func(ast.Expr) bool
	collect = func(e ast.Expr) bool {
		if p, ok := e.(*ast.ParenExpr); ok {
			return collect(p.X)
		}
		b, ok := e.(*ast.BinaryExpr)
		if !ok {
			return false
		}
		switch b.Op {
		case token.LOR:
			return collect(b.X) && collect(b.Y)
		case token.EQL:
			x, y := b.X, b.Y
			if _, ok := y.(*ast.Ident); ok {
				x, y = y, x
			}
			if id, ok := x.(*ast.Ident); !ok || id.Name != param {
				return false
			}
			v, err := stringLit(y)
			if err != nil {
				return false
			}
			values = append(values, v)
			return true
		}
		return false
	}
	if !collect(ret.Results[0]) {
		return nil
	}
	return values
}

func stringLit(e ast.Expr) (string, error) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", errors.New("expected a string literal")
	}
	return strconv.Unquote(lit.Value)
}

func intLit(e ast.Expr) (int, error) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.INT {
		return 0, errors.New("expected an integer literal")
	}
	return strconv.Atoi(lit.Value)
}

func (t *godebugTable) lookup(name string) *godebugInfo {
	for i := range t.all {
		if t.all[i].Name == name {
			return &t.all[i]
		}
	}
	return nil
}

// checkGodebugSyntax reports the errors of
// cmd/go/internal/modload.CheckGodebug that don't depend on the SDK.
func checkGodebugSyntax(k, v string) error {
	if strings.ContainsAny(k, " \t") {
		return errors.New("key contains space")
	}
	if strings.ContainsAny(v, " \t") {
		return errors.New("value contains space")
	}
	if strings.ContainsAny(k, ",") {
		return errors.New("key contains comma")
	}
	if strings.ContainsAny(v, ",") {
		return errors.New("value contains comma")
	}
	if k == "default" && (!strings.HasPrefix(v, "go") || !goverIsValid(v[len("go"):])) {
		return errors.New("value for default= must be goVERSION")
	}
	return nil
}

// checkGodebug mirrors cmd/go/internal/modload.CheckGodebug with the table and
// version of the SDK that links the binary instead of those of the go
// command. verb names the kind of setting in errors about unknown keys.
func (t *godebugTable) checkGodebug(verb, k, v, toolchainVersion string) error {
	if err := checkGodebugSyntax(k, v); err != nil {
		return err
	}
	if k == "default" {
		if goverCompare(v[len("go"):], toolchainVersion) > 0 {
			return fmt.Errorf("default=%s too new (toolchain is go%s)", v, toolchainVersion)
		}
		return nil
	}
	if t.lookup(k) != nil {
		return nil
	}
	for _, info := range t.removed {
		if info.Name == k {
			for _, old := range info.Old {
				if v == old {
					return fmt.Errorf("removed GODEBUG %q set to old value %q (https://go.dev/doc/godebug#go-1%v)", k, v, info.Removed)
				}
			}
			// Using a removed GODEBUG setting with a non-old value is ok (see go.dev/issue/76163).
			return nil
		}
	}
	return fmt.Errorf("unknown %s %q", verb, k)
}

var errNotGoDebug = errors.New("not //go:debug line")

// parseGoDebug mirrors cmd/go/internal/load.ParseGoDebug without the checks
// that depend on the SDK, which the link action performs.
func parseGoDebug(text string) (key, value string, err error) {
	if !strings.HasPrefix(text, "//go:debug") {
		return "", "", errNotGoDebug
	}
	i := strings.IndexAny(text, " \t")
	if i < 0 {
		if strings.TrimSpace(text) == "//go:debug" {
			return "", "", errors.New("missing key=value")
		}
		return "", "", errNotGoDebug
	}
	k, v, ok := strings.Cut(strings.TrimSpace(text[i:]), "=")
	if !ok {
		return "", "", errors.New("missing key=value")
	}
	if err := checkGodebugSyntax(k, v); err != nil {
		return "", "", err
	}
	return k, v, nil
}

// godebugDirective is a //go:debug line from the header of a compiled file.
type godebugDirective struct {
	Pos   string // file:line:col, relative to the execution root
	Key   string
	Value string
}

// collectGodebugDirectives returns the //go:debug directives in the headers of
// srcs, which are the compiled files of a package. Like checkDirectives in
// cmd/go/internal/work/exec.go, it reports invalid and repeated directives as
// errors.
func collectGodebugDirectives(srcs []fileInfo) ([]godebugDirective, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	var msg strings.Builder
	var directives []godebugDirective
	seen := make(map[string]string)
	for _, src := range srcs {
		if src.parsed == nil {
			continue
		}
		filename := src.filename
		if rel, err := filepath.Rel(cwd, filename); err == nil && !strings.HasPrefix(rel, "..") {
			filename = rel
		}
		// Like go/build, only consider the comments before the package clause.
		for _, group := range src.parsed.Comments {
			if group.Pos() >= src.parsed.Package {
				break
			}
			for _, c := range group.List {
				if !strings.HasPrefix(c.Text, "//go:debug") {
					continue
				}
				p := src.fset.Position(c.Slash)
				pos := fmt.Sprintf("%s:%d:%d", filename, p.Line, p.Column)
				k, v, err := parseGoDebug(c.Text)
				if err == errNotGoDebug {
					continue
				}
				if err != nil {
					fmt.Fprintf(&msg, "%s: invalid //go:debug: %v\n", pos, err)
					continue
				}
				if prev, ok := seen[k]; ok {
					fmt.Fprintf(&msg, "%s: repeated //go:debug for %v\n\t%s: previous //go:debug\n", pos, k, prev)
					continue
				}
				seen[k] = pos
				directives = append(directives, godebugDirective{Pos: pos, Key: k, Value: v})
			}
		}
	}
	if msg.Len() > 0 {
		return nil, errors.New(strings.TrimSuffix(msg.String(), "\n"))
	}
	return directives, nil
}

// writeGodebugDirectives writes directives to path, one per line as
// "pos\tkey=value".
func writeGodebugDirectives(path string, directives []godebugDirective) error {
	var out strings.Builder
	for _, d := range directives {
		fmt.Fprintf(&out, "%s\t%s=%s\n", d.Pos, d.Key, d.Value)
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
		pos, kv, ok := strings.Cut(s.Text(), "\t")
		k, v, ok2 := strings.Cut(kv, "=")
		if !ok || !ok2 {
			return nil, fmt.Errorf("%s: malformed line %q", path, s.Text())
		}
		directives = append(directives, godebugDirective{Pos: pos, Key: k, Value: v})
	}
	return directives, s.Err()
}

// defaultGODEBUG mirrors cmd/go/internal/load.defaultGODEBUG for a main
// package, using the table of the SDK that links the binary, whose version is
// toolchainVersion.
//
// goVersion is the language version of the main module, or empty if the
// build has none. Like the go command without a go.mod file, no setting then
// gets its old value unless a default= setting asks for it. godebugs are the
// key=value settings of the godebug lines of the main module's go.mod or
// go.work file. directives are the //go:debug directives of the main package,
// or of the package under test, its test files and its external test files, in
// that order.
//
// Every setting is validated against the table, which the go command does
// when it loads the go.mod file and compiles the package.
func defaultGODEBUG(table *godebugTable, toolchainVersion, goVersion string, godebugs []string, directives []godebugDirective, fips bool) (string, error) {
	var m map[string]string
	set := func(k, v string) {
		if m == nil {
			m = make(map[string]string)
		}
		m[k] = v
	}

	// If GOFIPS140 is set to anything but "off", default to GODEBUG=fips140=on.
	if fips {
		set("fips140", "on")
	}

	// Add directives from main module go.mod or go.work.
	var errs []string
	for _, g := range godebugs {
		k, v, ok := strings.Cut(g, "=")
		if !ok {
			errs = append(errs, fmt.Sprintf("invalid godebug %q: missing key=value", g))
			continue
		}
		if err := table.checkGodebug("godebug", k, v, toolchainVersion); err != nil {
			errs = append(errs, fmt.Sprintf("go_sdk.from_file: invalid godebug %q: %v", g, err))
			continue
		}
		set(k, v)
	}

	// Add directives from packages.
	for _, d := range directives {
		if err := table.checkGodebug("//go:debug setting", d.Key, d.Value, toolchainVersion); err != nil {
			errs = append(errs, fmt.Sprintf("%s: invalid //go:debug: %v", d.Pos, err))
			continue
		}
		set(d.Key, d.Value)
	}
	if len(errs) > 0 {
		return "", errors.New(strings.Join(errs, "\n"))
	}

	if goVersion == "" {
		goVersion = toolchainVersion
	}
	if v, ok := m["default"]; ok {
		delete(m, "default")
		v = strings.TrimPrefix(v, "go")
		if goverIsValid(v) {
			goVersion = v
		}
	}

	if defaults := godebugForGoVersion(table, goVersion); defaults != nil {
		// Apply m on top of defaults.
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
func godebugForGoVersion(table *godebugTable, v string) map[string]string {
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
	for _, info := range table.all {
		if n < info.Changed {
			def[info.Name] = info.Old
		}
	}
	return def
}

// goverVersion is a parsed Go version, as in internal/gover.
type goverVersion struct {
	major, minor, patch string
	kind                string // "", "alpha", "beta", "rc"
	pre                 string
}

// goverParse mirrors internal/gover.Parse, returning ok == false for an
// invalid version.
func goverParse(x string) (v goverVersion, ok bool) {
	cut := func(x string) (string, string, bool) {
		i := 0
		for i < len(x) && '0' <= x[i] && x[i] <= '9' {
			i++
		}
		if i == 0 || x[0] == '0' && i != 1 {
			return "", "", false
		}
		return x[:i], x[i:], true
	}

	// Parse major version.
	v.major, x, ok = cut(x)
	if !ok {
		return goverVersion{}, false
	}
	if x == "" {
		// Interpret "1" as "1.0.0".
		v.minor = "0"
		v.patch = "0"
		return v, true
	}

	// Parse . before minor version.
	if x[0] != '.' {
		return goverVersion{}, false
	}

	// Parse minor version.
	v.minor, x, ok = cut(x[1:])
	if !ok {
		return goverVersion{}, false
	}
	if x == "" {
		// Patch missing is same as "0" for older versions.
		// Starting in Go 1.21, patch missing is different from explicit .0.
		if goverCmpInt(v.minor, "21") < 0 {
			v.patch = "0"
		}
		return v, true
	}

	// Parse patch if present.
	if x[0] == '.' {
		v.patch, x, ok = cut(x[1:])
		if !ok || x != "" {
			return goverVersion{}, false
		}
		return v, true
	}

	// Parse prerelease.
	i := 0
	for i < len(x) && (x[i] < '0' || '9' < x[i]) {
		if x[i] < 'a' || 'z' < x[i] {
			return goverVersion{}, false
		}
		i++
	}
	if i == 0 {
		return goverVersion{}, false
	}
	v.kind, x = x[:i], x[i:]
	if x == "" {
		return v, true
	}
	v.pre, x, ok = cut(x)
	if !ok || x != "" {
		return goverVersion{}, false
	}

	return v, true
}

func goverIsValid(x string) bool {
	_, ok := goverParse(x)
	return ok
}

// goverCompare mirrors internal/gover.Compare: invalid versions compare less
// than valid ones and equal to each other.
func goverCompare(x, y string) int {
	vx, _ := goverParse(x)
	vy, _ := goverParse(y)
	if c := goverCmpInt(vx.major, vy.major); c != 0 {
		return c
	}
	if c := goverCmpInt(vx.minor, vy.minor); c != 0 {
		return c
	}
	if c := goverCmpInt(vx.patch, vy.patch); c != 0 {
		return c
	}
	if c := strings.Compare(vx.kind, vy.kind); c != 0 { // "" < alpha < beta < rc
		return c
	}
	if c := goverCmpInt(vx.pre, vy.pre); c != 0 {
		return c
	}
	return 0
}

func goverCmpInt(x, y string) int {
	if x == y {
		return 0
	}
	if len(x) < len(y) {
		return -1
	}
	if len(x) > len(y) {
		return +1
	}
	if x < y {
		return -1
	}
	return +1
}

var develGoVersion = regexp.MustCompile(`go1\.(\d+)`)

// goverLocal mirrors cmd/go/internal/gover.Local for the toolchain whose
// runtime.Version() is runtimeVersion. Development toolchains have a version
// like "devel go1.28-abcdef", for which the go command uses "1.28".
func goverLocal(runtimeVersion string) string {
	if v, ok := strings.CutPrefix(runtimeVersion, "go"); ok {
		// Some builds use custom suffixes; strip them.
		if i := strings.IndexAny(v, " \t-"); i >= 0 {
			v = v[:i]
		}
		if goverIsValid(v) {
			return v
		}
	}
	if m := develGoVersion.FindStringSubmatch(runtimeVersion); m != nil {
		return "1." + m[1]
	}
	return ""
}
