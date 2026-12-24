// Copyright 2022 The Bazel Authors. All rights reserved.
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

package bzltestutil

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/bazelbuild/rules_go/go/tools/coverdata"
)

// Lock in the COVERAGE_DIR during test setup in case the test uses e.g. os.Clearenv.
var coverageDir = os.Getenv("COVERAGE_DIR")

// ConvertCoverToLcov stores the coverage of this process in the lcov format in
// COVERAGE_DIR, where it is picked up by Bazel.
// covDir is the directory for raw counters that the testing package selected.
// process must write the raw counters of this process to dir, and the Go
// coverage profile of the counters in dir to profile.
// The conversion emits line and branch coverage, but not function coverage.
func ConvertCoverToLcov(covDir string, process func(dir, profile string) error) error {
	if coverageDir == "" {
		log.Printf("Not collecting coverage: COVERAGE_DIR is not set")
		return nil
	}

	// covDir and the file of -test.coverprofile can be shared with other
	// processes, for example if the test runs copies of itself. Use a private
	// directory, so that the report has only the counters of this process. Go
	// ignores directories in covDir. COVERAGE_DIR can have less space, because
	// it is only for reports.
	dir, err := os.MkdirTemp(covDir, "lcov")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	// This optional file lists the metadata of packages that are not linked
	// into the test. Their lines belong in the report, with a count of zero.
	const metaFiles = "metafiles.txt"
	if data, err := os.ReadFile(filepath.Join(covDir, metaFiles)); err == nil {
		if err := os.WriteFile(filepath.Join(dir, metaFiles), data, 0o666); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	profile := filepath.Join(dir, "profile")
	if err := process(dir, profile); err != nil {
		return err
	}
	in, err := os.Open(profile)
	if err != nil {
		return err
	}
	defer in.Close()

	return ConvertCoverFromReaderToLcov(in)
}

func ConvertCoverFromReaderToLcov(in io.Reader) error {
	if coverageDir == "" {
		log.Printf("Not collecting coverage: COVERAGE_DIR is not set")
		return nil
	}
	// All *.dat files in $COVERAGE_DIR will be merged by Bazel's lcov_merger tool.
	out, err := os.CreateTemp(coverageDir, "go_coverage.*.dat")
	if err != nil {
		return err
	}
	if err := convertCoverToLcov(in, out); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

var _coverLinePattern = regexp.MustCompile(`^(?P<path>.+):(?P<startLine>\d+)\.(?P<startColumn>\d+),(?P<endLine>\d+)\.(?P<endColumn>\d+) (?P<numStmt>\d+) (?P<count>\d+)$`)

const (
	_pathIdx      = 1
	_startLineIdx = 2
	_endLineIdx   = 4
	_numStmtIdx   = 6
	_countIdx     = 7
)

func convertCoverToLcov(coverReader io.Reader, lcovWriter io.Writer) error {
	cover := bufio.NewScanner(coverReader)
	lcov := bufio.NewWriter(lcovWriter)
	currentPath := ""
	var lineCounts map[uint32]uint32
	for cover.Scan() {
		l := cover.Text()
		m := _coverLinePattern.FindStringSubmatch(l)
		if m == nil {
			if strings.HasPrefix(l, "mode: ") {
				continue
			}
			return fmt.Errorf("invalid go cover line: %s", l)
		}

		if m[_pathIdx] != currentPath {
			if currentPath != "" {
				if err := emitLcovLines(lcov, currentPath, lineCounts); err != nil {
					return err
				}
			}
			currentPath = m[_pathIdx]
			lineCounts = make(map[uint32]uint32)
		}

		// Blocks without statements, such as empty function bodies, have
		// nothing to cover. "go tool cover" excludes them as well.
		numStmt, err := strconv.ParseUint(m[_numStmtIdx], 10, 32)
		if err != nil {
			return err
		}
		if numStmt == 0 {
			continue
		}

		startLine, err := strconv.ParseUint(m[_startLineIdx], 10, 32)
		if err != nil {
			return err
		}
		endLine, err := strconv.ParseUint(m[_endLineIdx], 10, 32)
		if err != nil {
			return err
		}
		count, err := strconv.ParseUint(m[_countIdx], 10, 32)
		if err != nil {
			return err
		}
		for line := uint32(startLine); line <= uint32(endLine); line++ {
			prevCount, ok := lineCounts[line]
			if !ok || uint32(count) > prevCount {
				lineCounts[line] = uint32(count)
			}
		}
	}
	if err := cover.Err(); err != nil {
		return err
	}
	if currentPath != "" {
		if err := emitLcovLines(lcov, currentPath, lineCounts); err != nil {
			return err
		}
	}
	return lcov.Flush()
}

func emitLcovLines(lcov io.StringWriter, path string, lineCounts map[uint32]uint32) error {
	srcName, ok := coverdata.SrcPathMapping[path]
	if !ok {
		srcName = path
	}
	_, err := lcov.WriteString(fmt.Sprintf("SF:%s\n", srcName))
	if err != nil {
		return err
	}

	// Emit the coverage counters for the individual source lines.
	sortedLines := make([]uint32, 0, len(lineCounts))
	for line := range lineCounts {
		sortedLines = append(sortedLines, line)
	}
	sort.Slice(sortedLines, func(i, j int) bool { return sortedLines[i] < sortedLines[j] })
	numCovered := 0
	for _, line := range sortedLines {
		count := lineCounts[line]
		if count > 0 {
			numCovered++
		}
		_, err := lcov.WriteString(fmt.Sprintf("DA:%d,%d\n", line, count))
		if err != nil {
			return err
		}
	}
	// Emit a summary containing the number of all/covered lines and end the info for the current source file.
	_, err = lcov.WriteString(fmt.Sprintf("LH:%d\nLF:%d\nend_of_record\n", numCovered, len(sortedLines)))
	if err != nil {
		return err
	}
	return nil
}
