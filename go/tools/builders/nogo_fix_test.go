package main

import (
	"bytes"
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"golang.org/x/tools/go/analysis"
)

func TestGetFixes_SuccessCases(t *testing.T) {
	fset := token.NewFileSet()
	f := fset.AddFile("file1.go", fset.Base(), 100)
	f.AddLine(0)
	f.AddLine(20)
	f.AddLine(40)
	f.AddLine(60)
	f.AddLine(80)

	f = fset.AddFile("file2.go", fset.Base(), 100)
	f.AddLine(0)
	f.AddLine(20)
	f.AddLine(40)
	f.AddLine(60)
	f.AddLine(80)

	diagnosticEntries := []diagnosticEntry{
		{
			analyzerName: "analyzer1",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Moving some text in the same file.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(5), End: token.Pos(13), NewText: []byte("new_text")},
							{Pos: token.Pos(55), End: token.Pos(63)},
						},
					},
				},
			},
		},
		{
			analyzerName: "analyzer1",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Moving some text across files.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(15), End: token.Pos(23), NewText: []byte("new_text")},
							{Pos: token.Pos(155), End: token.Pos(163)},
						},
					},
				},
			},
		},
		{
			analyzerName: "analyzer2",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Delete some text
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(25), End: token.Pos(30)},
						},
					},
				},
			},
		},
		{
			analyzerName: "analyzer2",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Adding some text.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(115), End: token.Pos(115), NewText: []byte("new_text")},
						},
					},
				},
			},
		},
		{
			analyzerName: "analyzer3",
			Diagnostic: analysis.Diagnostic{
				// multiple suggested fixes, the first one conflict with other fixes.
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// All edits are ignored.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(29), End: token.Pos(39), NewText: []byte("conflicting change")},
							{Pos: token.Pos(65), End: token.Pos(73)},
						},
					},
					{
						// All edits are kept.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(42), End: token.Pos(52), NewText: []byte("good change")},
							{Pos: token.Pos(65), End: token.Pos(73)},
						},
					},
				},
			},
		},
	}

	fileChanges, err := getFixes(diagnosticEntries, fset)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, c := range fileChanges {
		sort.Stable(byStartEnd(c.changes))
		var expect []nogoEdit
		switch c.fileName {
		case "file1.go":
			expect = []nogoEdit{
				{Start: 4, End: 12, New: "new_text", analyzerName: "analyzer1"},
				{Start: 14, End: 22, New: "new_text", analyzerName: "analyzer1"},
				{Start: 24, End: 29, analyzerName: "analyzer2"},
				{Start: 41, End: 51, New: "good change", analyzerName: "analyzer3"},
				{Start: 54, End: 62, analyzerName: "analyzer1"},
				{Start: 64, End: 72, analyzerName: "analyzer3"},
			}
		case "file2.go":
			expect = []nogoEdit{
				{Start: 13, End: 13, New: "new_text", analyzerName: "analyzer2"},
				{Start: 53, End: 61, analyzerName: "analyzer1"},
			}
		}
		if !reflect.DeepEqual(c.changes, expect) {
			t.Errorf("unexpected changes for file %s:\n\tgot:\t%v\n\twant:\t%v", c.fileName, c.changes, expect)
		}
	}
}

func TestGetFixes_Conflict(t *testing.T) {
	fset := token.NewFileSet()
	f := fset.AddFile("file1.go", fset.Base(), 100)
	f.AddLine(0)
	f.AddLine(20)
	f.AddLine(40)
	f.AddLine(60)
	f.AddLine(80)

	diagnosticEntries := []diagnosticEntry{
		{
			analyzerName: "analyzer1",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Moving some text in the same file.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(5), End: token.Pos(13), NewText: []byte("new_text")},
							{Pos: token.Pos(55), End: token.Pos(63)},
						},
					},
				},
			},
		},
		{
			analyzerName: "analyzer2",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{
					{
						// Delete some text.
						TextEdits: []analysis.TextEdit{
							{Pos: token.Pos(55), End: token.Pos(62)},
						},
					},
				},
			},
		},
	}
	expectedError := `ignoring suggested fixes from analyzer "analyzer2"`
	detailedExpectedError := `because:
	- overlapping suggestions from "analyzer2" and "analyzer1" at {Start:54,End:61,New:""} and {Start:54,End:62,New:""}`

	fileChanges, err := getFixes(diagnosticEntries, fset)
	if err == nil || !strings.Contains(err.Error(), expectedError) || !strings.Contains(err.Error(), detailedExpectedError) {
		t.Errorf("expected errors: %s or %s\ngot:%v+", expectedError, detailedExpectedError, err)
	}
	expectedChanges := []fileChange{
		{
			fileName: "file1.go",
			changes: []nogoEdit{
				{Start: 4, End: 12, New: "new_text", analyzerName: "analyzer1"},
				{Start: 54, End: 62, analyzerName: "analyzer1"},
			},
		},
	}
	if !reflect.DeepEqual(fileChanges, expectedChanges) {
		t.Errorf("unexpected changes:\n\tgot:\t%v\n\twant:\t%v", fileChanges, expectedChanges)
	}
}

func TestGetFixes_NoFixes(t *testing.T) {
	fset := token.NewFileSet()

	diagnosticEntries := []diagnosticEntry{
		{
			analyzerName: "analyzer1",
			Diagnostic: analysis.Diagnostic{
				SuggestedFixes: []analysis.SuggestedFix{},
			},
		},
	}

	fileChanges, err := getFixes(diagnosticEntries, fset)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if fileChanges != nil {
		t.Errorf("expected no file changes, got: %v", fileChanges)
	}
}

func TestValidate_Success(t *testing.T) {
	edits := []nogoEdit{
		{Start: 20, End: 30, New: "new_text"},
		{Start: 0, End: 10},
		{Start: 20, End: 30, New: "new_text"},
	}
	original := make([]nogoEdit, len(edits))
	copy(original, edits)

	result, err := validate(edits)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(edits, original) {
		t.Errorf("validate should not change the input:\n\tgot:\t%v\n\twant:\t%v", edits, original)
	}
	expect := []nogoEdit{
		{Start: 0, End: 10},
		{Start: 20, End: 30, New: "new_text"},
	}
	if !reflect.DeepEqual(result, expect) {
		t.Errorf("unexpected result:\n\tgot:\t%v\n\twant:\t%v", result, expect)
	}
}

func TestValidate_Failure(t *testing.T) {
	tests := []struct{
		name string
		edits []nogoEdit
		expectedErr string
	}{
		{
			name: "conflicts",
			edits: []nogoEdit{
				{Start: 20, End: 30, New: "new_text", analyzerName: "analyzer1"},
				{Start: 25, End: 35, analyzerName: "analyzer2"},
			},
			expectedErr: `overlapping suggestions from "analyzer1" and "analyzer2" at {Start:20,End:30,New:"new_text"} and {Start:25,End:35,New:""}`,
		},
		{
			name: "invalid edits",
			edits: []nogoEdit{
				{Start: 20, End: 10, New: "new_text", analyzerName: "analyzer1"},
			},
			expectedErr: `invalid suggestion from "analyzer1": {Start:20,End:10,New:"new_text"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validate(tt.edits)
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if err.Error() != tt.expectedErr {
				t.Errorf("unexpected error:\n\tgot:\t%s\n\twant:\t%s", err.Error(), tt.expectedErr)
			}
		})
	}
}

func TestWritePatch(t *testing.T) {
	tmpDir := t.TempDir()

	file1 := tmpDir + "/file1.go"
	err := os.WriteFile(file1, []byte("package main\nfunc Hello() {}\n"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file1.go: %v", err)
	}

	file2 := tmpDir + "/file2.go"

	err = os.WriteFile(file2, []byte("package main\nvar x = 10\n"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file2.go: %v", err)
	}

	// Multiple trailing newlines.
	file3 := tmpDir + "/file3.go"
	err = os.WriteFile(file3, []byte("package main\n\n\n"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file3.go: %v", err)
	}

	// No trailing newlines.
	file4 := tmpDir + "/file4.go"
	err = os.WriteFile(file4, []byte("package main\nfunc Bye() {}"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file4.go: %v", err)
	}

	// Tab indents.
	file5 := tmpDir + "/file5.go"
	err = os.WriteFile(file5, []byte("package main\n\nfunc foo() {\n\tx := 1\n\ty := 2\n}\n"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file5.go: %v", err)
	}

	// Lines starting with diff markers.
	file6 := tmpDir + "/file6.go"
	err = os.WriteFile(file6, []byte("package main\n\n// -deprecated\nfunc bar() {} // +new\n"), 0644)
	if err != nil {
		t.Fatalf("Failed to create temporary file6.go: %v", err)
	}

	// Two nearby edits share a hunk, so a later hunk starts after the lines between them.
	file7Content := "package main\n\n"
	for i := 1; i <= 20; i++ {
		file7Content += fmt.Sprintf("var v%d = %d\n", i, i)
	}
	file7 := tmpDir + "/file7.go"
	if err := os.WriteFile(file7, []byte(file7Content), 0644); err != nil {
		t.Fatalf("Failed to create temporary file7.go: %v", err)
	}
	v1 := strings.Index(file7Content, "var v1 ")
	v3 := strings.Index(file7Content, "var v3 ") + len("var v3 = 3")
	v18 := strings.Index(file7Content, "var v18 ") + len("var v18 = 18")

	tests := []struct {
		name        string
		fileChanges []fileChange
		expected    string
		expectErr   bool
	}{
		{
			name: "valid patch for multiple files",
			fileChanges: []fileChange{
				{fileName: file1, changes: []nogoEdit{{Start: 27, End: 27, New: "\nHello, world!\n"}}}, // Add to function body
				{fileName: file2, changes: []nogoEdit{{Start: 24, End: 24, New: "var y = 20\n"}}},      // Add a new variable
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,2 +1,4 @@
 package main
-func Hello() {}
+func Hello() {
+Hello, world!
+}
--- %s
+++ %s
@@ -1,2 +1,3 @@
 package main
 var x = 10
+var y = 20
`, filepath.Join("a", file1), filepath.Join("b", file1), filepath.Join("a", file2), filepath.Join("b", file2)),
		},
		{
			name: "multiple trailing newlines",
			fileChanges: []fileChange{
				{fileName: file3, changes: []nogoEdit{{Start: 0, End: 15, New: "package main\n"}}},
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,3 +1 @@
 package main
-
-
`, filepath.Join("a", file3), filepath.Join("b", file3)),
		},
		{
			name: "no trailing newline",
			fileChanges: []fileChange{
				{fileName: file4, changes: []nogoEdit{{Start: 18, End: 21, New: "Hello"}}},
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,2 +1,2 @@
 package main
-func Bye() {}
\ No newline at end of file
+func Hello() {}
\ No newline at end of file
`, filepath.Join("a", file4), filepath.Join("b", file4)),
		},
		{
			name: "tab-indented lines",
			fileChanges: []fileChange{
				{fileName: file5, changes: []nogoEdit{{Start: 33, End: 34, New: "42"}}},
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,6 +1,6 @@
 package main
 
 func foo() {
-	x := 1
+	x := 42
 	y := 2
 }
`, filepath.Join("a", file5), filepath.Join("b", file5)),
		},
		{
			name: "lines starting with diff markers",
			fileChanges: []fileChange{
				{fileName: file6, changes: []nogoEdit{{Start: 34, End: 37, New: "baz"}}},
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,4 +1,4 @@
 package main
 
 // -deprecated
-func bar() {} // +new
+func baz() {} // +new
`, filepath.Join("a", file6), filepath.Join("b", file6)),
		},
		{
			name: "hunk after a hunk with joined edits",
			fileChanges: []fileChange{
				{fileName: file7, changes: []nogoEdit{
					{Start: v1, End: v1, New: "var v0 = 0\n"},
					{Start: v3, End: v3, New: "0"},
					{Start: v18, End: v18, New: "0"},
				}},
			},
			expected: fmt.Sprintf(`--- %s
+++ %s
@@ -1,8 +1,9 @@
 package main
 
+var v0 = 0
 var v1 = 1
 var v2 = 2
-var v3 = 3
+var v3 = 30
 var v4 = 4
 var v5 = 5
 var v6 = 6
@@ -17,6 +18,6 @@
 var v15 = 15
 var v16 = 16
 var v17 = 17
-var v18 = 18
+var v18 = 180
 var v19 = 19
 var v20 = 20
`, filepath.Join("a", file7), filepath.Join("b", file7)),
		},
		{
			name: "file not found",
			fileChanges: []fileChange{
				{fileName: "nonexistent.go", changes: []nogoEdit{{Start: 0, End: 0, New: "new content"}}},
			},
			expectErr: true,
		},
		{
			name:      "no edits",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var patchWriter bytes.Buffer
			err := writePatch(&patchWriter, tt.fileChanges)

			// Verify error expectation
			if (err != nil) != tt.expectErr {
				t.Fatalf("expected error: %v, got: %v", tt.expectErr, err)
			}

			// If no error, verify the patch output
			actual := patchWriter.String()
			if err == nil && actual != tt.expected {
				t.Errorf("expected patch:\n%s\ngot:\n%s", tt.expected, actual)
			}
		})
	}
}
