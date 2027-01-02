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

//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
)

// exportPipe is a named pipe that the compiler writes a newline to once it
// has written the export data (see -exportpipe in cmd/compile).
type exportPipe struct {
	r, w *os.File
}

func newExportPipe(dir string) (*exportPipe, error) {
	path := filepath.Join(dir, "export.fifo")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return nil, err
	}
	// Opening the read end without O_NONBLOCK would wait for a writer.
	r0, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		os.Remove(path)
		return nil, err
	}
	// Keep a write end open so that reads block instead of returning EOF
	// before the compiler opens the pipe.
	w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		r0.Close()
		os.Remove(path)
		return nil, err
	}
	r, err := os.Open(path)
	r0.Close()
	if err != nil {
		w.Close()
		os.Remove(path)
		return nil, err
	}
	return &exportPipe{r: r, w: w}, nil
}

func (p *exportPipe) path() string { return p.r.Name() }

// wait blocks until the compiler signals that the export data has been
// written, in which case it returns true, or until close is called.
func (p *exportPipe) wait() bool {
	var b [1]byte
	n, err := p.r.Read(b[:])
	return err == nil && n == 1 && b[0] == '\n'
}

func (p *exportPipe) close() {
	// A concurrent Read may miss EOF on Darwin, so wake it up with a byte
	// that the compiler never writes.
	p.w.Write([]byte{0})
	p.w.Close()
	p.r.Close()
	os.Remove(p.r.Name())
}
