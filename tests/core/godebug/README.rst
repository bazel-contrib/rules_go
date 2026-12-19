GODEBUG defaults
================

godebug_test
------------
Verifies that Go binaries and tests get the default GODEBUG that the go
command derives from the root module's ``go_sdk.from_file`` go.mod file and
from the ``//go:debug`` directives of the main package or the package under
test, and that invalid settings fail the build.
