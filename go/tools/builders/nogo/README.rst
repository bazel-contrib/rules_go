nogo runtime
============

This package loads Go source and dependency exports, runs the configured
analyzers, and writes analysis facts and suggested fixes. The generated nogo
launcher supplies the analyzers and configuration, expands Bazel parameter
files, and reports the runtime's diagnostics and exit code.

The bootstrap builder communicates with nogo through this process protocol
rather than importing the runtime, which depends on x/tools. The tests here
cover suggested fixes, nolint directives, and Go version handling.
