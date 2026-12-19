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

func TestDropLdflags(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ldflags    string
		unrecorded []string
		want       string
	}{
		{
			name:       "toolchain flags",
			ldflags:    `"-Lout/lib" "-lc++" "-pthread" "-lresolv"`,
			unrecorded: []string{"-Lout/lib", "-lc++"},
			want:       `"-pthread" "-lresolv"`,
		},
		{
			name:       "after a sanitizer flag",
			ldflags:    `"-fsanitize=memory" "-Lout/lib" "-pthread"`,
			unrecorded: []string{"-Lout/lib"},
			want:       `"-fsanitize=memory" "-pthread"`,
		},
		{
			name:       "no toolchain flags",
			ldflags:    `"-pthread" "-lresolv"`,
			unrecorded: nil,
			want:       `"-pthread" "-lresolv"`,
		},
		{
			name:       "flags the go command was not given",
			ldflags:    `"-pthread"`,
			unrecorded: []string{"-Lout/lib"},
			want:       `"-pthread"`,
		},
		{
			name:       "kept flag starts with the first flag",
			ldflags:    `"-L" "out/lib" "-Lother"`,
			unrecorded: []string{"-L", "out/lib"},
			want:       `"-Lother"`,
		},
		{
			name:       "only kept flag is the first flag",
			ldflags:    `"-pthread" "-Lout/lib" "-pthread"`,
			unrecorded: []string{"-pthread", "-Lout/lib"},
			want:       `"-pthread" "-Lout/lib" "-pthread"`,
		},
		{
			name:       "last kept flag is the first flag",
			ldflags:    `"-lpthread" "-Lout/lib" "-pthread" "-lpthread"`,
			unrecorded: []string{"-lpthread", "-Lout/lib"},
			want:       `"-lpthread" "-Lout/lib" "-pthread" "-lpthread"`,
		},
		{
			name:       "last kept flags are the first flags",
			ldflags:    `"-pthread" "-lresolv" "-Lout/lib" "-pthread" "-lresolv"`,
			unrecorded: []string{"-pthread", "-lresolv", "-Lout/lib"},
			want:       `"-pthread" "-lresolv" "-Lout/lib" "-pthread" "-lresolv"`,
		},
		{
			name:       "first flag is not the last kept flag",
			ldflags:    `"-pthread" "-Lout/lib" "-pthread" "-lresolv"`,
			unrecorded: []string{"-pthread", "-Lout/lib"},
			want:       `"-pthread" "-lresolv"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := dropLdflags(tc.ldflags, tc.unrecorded); got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
		})
	}
}
