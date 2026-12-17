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

package tags_subset_test

import (
	"reflect"
	"testing"

	"github.com/bazelbuild/rules_go/tests/core/transition/tags_subset_lib"
)

// TestDepBuiltWithSubsetOfTags verifies that a test built with the tags
// dropped_tag and kept_tag can depend on a library that a transition builds
// with only kept_tag.
func TestDepBuiltWithSubsetOfTags(t *testing.T) {
	if got, want := tags_subset_lib.Tags, []string{"kept_tag"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got tags %v, want %v", got, want)
	}
}
