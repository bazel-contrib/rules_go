/* Copyright 2026 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import "testing"

func TestDropOutputDirLdflags(t *testing.T) {
	for _, tc := range []struct {
		name    string
		ldflags string
		want    string
	}{
		{
			name:    "output directories",
			ldflags: `"-fuse-ld=lld" "-Lbazel-out/cfg/bin/lib" "-Wl,-rpath,bazel-out/cfg/bin/lib" "bazel-out/cfg/bin/libunwind.a" "-lresolv"`,
			want:    `"-fuse-ld=lld" "-lresolv"`,
		},
		{
			name:    "no output directory",
			ldflags: `"-Wl,--push-state,-no-as-needed" "-fsanitize=address" "-Lexternal/toolchain/lib" "-pthread"`,
			want:    `"-Wl,--push-state,-no-as-needed" "-fsanitize=address" "-Lexternal/toolchain/lib" "-pthread"`,
		},
		{
			name:    "path in the next argument",
			ldflags: `"-L" "bazel-out/cfg/bin/lib" "--sysroot" "external/sysroot" "-Wl,-rpath" "-Wl,bazel-out/cfg/bin/lib" "-pthread"`,
			want:    `"--sysroot" "external/sysroot" "-pthread"`,
		},
		{
			name:    "path after a forwarding flag",
			ldflags: `"-Xlinker" "-rpath" "-Xlinker" "bazel-out/cfg/bin/lib" "-Xlinker" "bazel-out/cfg/bin/a.lds" "-Xlinker" "-z" "-Xlinker" "now"`,
			want:    `"-Xlinker" "-z" "-Xlinker" "now"`,
		},
		{
			name:    "input after a flag without a path",
			ldflags: `"-pie" "bazel-out/cfg/bin/crt1.o" "-pthread"`,
			want:    `"-pie" "-pthread"`,
		},
		{
			name:    "flag without its argument",
			ldflags: `"-pthread" "-L"`,
			want:    `"-pthread" "-L"`,
		},
		{
			name:    "not quoted",
			ldflags: `-Lbazel-out/cfg/bin/lib`,
			want:    `-Lbazel-out/cfg/bin/lib`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dropOutputDirLdflags(tc.ldflags); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
