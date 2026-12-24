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

package custom_malloc_test

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_test")
load("@rules_cc//cc:cc_import.bzl", "cc_import")
load("@rules_cc//cc:cc_library.bzl", "cc_library")
load(":defs.bzl", "cc_info_only")

# malloc_dep_a.o is pulled in early by dep_user (a cdep), but malloc_dep_b.o is
# only referenced by the malloc. With order-sensitive linkers, that only links
# if the malloc and its deps come after all cdeps.
cc_library(
    name = "malloc_dep",
    srcs = [
        "malloc_dep_a.c",
        "malloc_dep_b.c",
    ],
)

cc_library(
    name = "dep_user",
    srcs = ["dep_user.c"],
    deps = [":malloc_dep"],
)

cc_library(
    name = "marker_malloc",
    srcs = ["marker_malloc.c"],
    deps = [":malloc_dep"],
)

go_binary(
    name = "link_order",
    srcs = ["link_order.go"],
    cdeps = [":dep_user"],
    cgo = True,
    pure = "off",
)

# Like tcmalloc, the replacement malloc is an alwayslink library.
cc_library(
    name = "counting_malloc",
    srcs = ["counting_malloc.c"],
    alwayslink = True,
)

go_test(
    name = "counting_test",
    srcs = [
        "counting.go",
        "counting_test.go",
    ],
    cgo = True,
    pure = "off",
)

# Only links if the C++ runtime is linked after it, since no other C++ code is
# linked into cxx_malloc_bin.
cc_library(
    name = "cxx_malloc",
    srcs = ["cxx_malloc.cc"],
    alwayslink = True,
)

go_binary(
    name = "cxx_malloc_bin",
    srcs = ["cxx_malloc_bin.go"],
    cgo = True,
    pure = "off",
)

# Fails to link, so builds only succeed if it isn't linked.
cc_library(
    name = "unlinkable_malloc",
    srcs = ["unlinkable_malloc.c"],
    alwayslink = True,
)

go_binary(
    name = "pure_bin",
    srcs = ["main.go"],
    pure = "on",
)

# Executables that default to PIE link externally even without C code, so pin
# the link mode.
go_binary(
    name = "std_cgo_bin",
    srcs = ["std_cgo.go"],
    linkmode = "normal",
    pure = "off",
)

# A prebuilt archive marked alwayslink, whose name doesn't end in .lo. Nothing
# refers to its only object, so it is only linked if the archive is linked whole.
cc_library(
    name = "init_malloc_objects",
    srcs = ["init_malloc.c"],
)

genrule(
    name = "init_malloc_archive",
    srcs = [":init_malloc_objects"],
    outs = ["libinit_malloc.a"],
    cmd = "for f in $(locations :init_malloc_objects); do case $$f in *.a) cp $$f $@;; esac; done",
)

cc_import(
    name = "init_malloc",
    static_library = ":libinit_malloc.a",
    alwayslink = True,
)

go_binary(
    name = "init_malloc_bin",
    srcs = [
        "init_malloc_bin.go",
        "init_malloc_state.c",
    ],
    cgo = True,
    pure = "off",
)

# A dynamic library that the malloc target doesn't list in its runfiles. It
# comes from a cc_library, since a cc_binary would itself depend on the malloc.
# Only TestDynamicMallocRunfiles builds it, which only runs on Linux.
cc_library(
    name = "dyn_malloc_objects",
    srcs = ["dyn_malloc.c"],
)

genrule(
    name = "dyn_malloc_library",
    srcs = [":dyn_malloc_objects"],
    outs = ["libdyn_malloc.so"],
    cmd = "for f in $(locations :dyn_malloc_objects); do case $$f in *.so) cp $$f $@;; esac; done",
)

cc_import(
    name = "dyn_malloc_import",
    shared_library = ":libdyn_malloc.so",
)

cc_info_only(
    name = "dyn_malloc",
    dep = ":dyn_malloc_import",
)

go_binary(
    name = "dyn_malloc_bin",
    srcs = ["dyn_malloc_bin.go"],
    cgo = True,
    pure = "off",
)
-- defs.bzl --
load("@rules_cc//cc/common:cc_info.bzl", "CcInfo")

def _cc_info_only_impl(ctx):
    return [ctx.attr.dep[CcInfo]]

cc_info_only = rule(
    implementation = _cc_info_only_impl,
    attrs = {"dep": attr.label(providers = [CcInfo])},
)
-- init_malloc.c --
extern int malloc_initialized;

__attribute__((constructor)) static void init_malloc(void) {
  malloc_initialized = 1;
}
-- init_malloc_state.c --
int malloc_initialized = 0;
-- init_malloc_bin.go --
package main

/*
extern int malloc_initialized;
*/
import "C"

import "fmt"

func main() {
	fmt.Println(C.malloc_initialized)
}
-- dyn_malloc.c --
int dyn_malloc_marker(void) { return 7; }
-- dyn_malloc_bin.go --
package main

/*
int dyn_malloc_marker(void);
*/
import "C"

import "fmt"

func main() {
	fmt.Println(C.dyn_malloc_marker())
}
-- malloc_dep_a.c --
int malloc_dep_a(void) { return 1; }
-- malloc_dep_b.c --
int malloc_dep_b(void) { return 41; }
-- dep_user.c --
int malloc_dep_a(void);

int dep_user(void) { return malloc_dep_a(); }
-- marker_malloc.c --
int malloc_dep_b(void);

int malloc_marker(void) { return malloc_dep_b() + 1; }
-- link_order.go --
package main

/*
int dep_user(void);
int malloc_marker(void);
*/
import "C"

import "fmt"

func main() {
	fmt.Println(C.dep_user(), C.malloc_marker())
}
-- counting_malloc.c --
#include <stddef.h>

extern void *__libc_malloc(size_t size);
extern void *__libc_calloc(size_t nmemb, size_t size);
extern void *__libc_realloc(void *ptr, size_t size);
extern void __libc_free(void *ptr);

static unsigned long calls;

static void count(void) { __atomic_fetch_add(&calls, 1, __ATOMIC_RELAXED); }

void *malloc(size_t size) {
  count();
  return __libc_malloc(size);
}

void *calloc(size_t nmemb, size_t size) {
  count();
  return __libc_calloc(nmemb, size);
}

void *realloc(void *ptr, size_t size) {
  count();
  return __libc_realloc(ptr, size);
}

void free(void *ptr) { __libc_free(ptr); }

unsigned long counting_malloc_calls(void) {
  return __atomic_load_n(&calls, __ATOMIC_RELAXED);
}
-- counting.go --
package counting

/*
#include <stdlib.h>

unsigned long counting_malloc_calls(void);
*/
import "C"

func mallocCalls() uint64 { return uint64(C.counting_malloc_calls()) }

func allocate() { C.free(C.malloc(16)) }
-- counting_test.go --
package counting

import "testing"

func TestCustomMallocIsUsed(t *testing.T) {
	before := mallocCalls()
	allocate()
	if after := mallocCalls(); after <= before {
		t.Errorf("malloc calls went from %d to %d, want an increase", before, after)
	}
}
-- cxx_malloc.cc --
extern "C" int cxx_malloc_marker(void) {
  try {
    throw 1;
  } catch (int i) {
    return i;
  }
}
-- cxx_malloc_bin.go --
package main

/*
int cxx_malloc_marker(void);
*/
import "C"

import "fmt"

func main() {
	fmt.Println(C.cxx_malloc_marker())
}
-- unlinkable_malloc.c --
void undefined_function(void);

void unlinkable_malloc(void) { undefined_function(); }
-- main.go --
package main

func main() {}
-- std_cgo.go --
package main

import _ "runtime/cgo"

func main() {}
`,
	})
}

// skipIfMarkerUnresolvable skips tests whose cgo code calls a marker that only
// the malloc defines. Before the final link, cgo links each package to read its
// symbols, and only allows unresolved symbols there on Linux and macOS. Real
// mallocs don't have this problem, since the C library defines malloc too.
func skipIfMarkerUnresolvable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("MinGW can't resolve symbols that only the final link provides")
	}
}

func TestLinkOrder(t *testing.T) {
	skipIfMarkerUnresolvable(t)
	out, err := bazel_testing.BazelOutput("run", "--custom_malloc=//:marker_malloc", "//:link_order")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "1 42"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestCxxMalloc(t *testing.T) {
	skipIfMarkerUnresolvable(t)
	out, err := bazel_testing.BazelOutput("run", "--custom_malloc=//:cxx_malloc", "//:cxx_malloc_bin")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestAlwayslinkImportedMalloc(t *testing.T) {
	out, err := bazel_testing.BazelOutput("run", "--custom_malloc=//:init_malloc", "//:init_malloc_bin")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "1"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestDynamicMallocRunfiles(t *testing.T) {
	// The fixture renames the .so that cc_library builds, which only works with
	// ELF: a renamed macOS dylib keeps its install name, and Windows also needs
	// an interface library. Staging the runfiles is the same on all platforms.
	if runtime.GOOS != "linux" {
		t.Skip("the dynamic library fixture is Linux-only")
	}
	out, err := bazel_testing.BazelOutput("run", "--custom_malloc=//:dyn_malloc", "//:dyn_malloc_bin")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(out)), "7"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	manifest, err := os.ReadFile("bazel-bin/dyn_malloc_bin_/dyn_malloc_bin.runfiles_manifest")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(manifest), "libdyn_malloc.so") {
		t.Errorf("libdyn_malloc.so not in the runfiles of //:dyn_malloc_bin:\n%s", manifest)
	}
}

func TestNoMallocWithoutFlag(t *testing.T) {
	skipIfMarkerUnresolvable(t)
	// malloc_marker is only defined by the malloc, so linking without it fails.
	_, stderr, err := bazel_testing.BazelOutputWithInput(nil, "build", "//:link_order")
	if err == nil {
		t.Fatal("expected //:link_order to fail to link without --custom_malloc")
	}
	if !strings.Contains(string(stderr), "malloc_marker") {
		t.Fatalf("expected an undefined malloc_marker, got:\n%s", stderr)
	}
}

func TestMallocReplacesSystemMalloc(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("counting_malloc forwards to glibc")
	}
	if err := bazel_testing.RunBazel("test", "--custom_malloc=//:counting_malloc", "//:counting_test"); err != nil {
		t.Fatal(err)
	}
}

func TestMallocIgnoredWithoutCCode(t *testing.T) {
	for _, target := range []string{"//:pure_bin", "//:std_cgo_bin"} {
		t.Run(target, func(t *testing.T) {
			// On other platforms, such as macOS on arm64, where Go treats every
			// executable as PIE, Go links cgo externally even without C code.
			if target == "//:std_cgo_bin" && runtime.GOOS != "linux" {
				t.Skip("Go may link cgo externally without C code")
			}
			if err := bazel_testing.RunBazel("build", "--custom_malloc=//:unlinkable_malloc", target); err != nil {
				t.Fatal(err)
			}
		})
	}
}
