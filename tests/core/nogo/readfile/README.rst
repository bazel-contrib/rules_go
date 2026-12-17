nogo Pass.ReadFile
==================

.. _nogo: /go/nogo.rst
.. _inline: https://pkg.go.dev/golang.org/x/tools/go/analysis/passes/inline

Tests that `nogo`_ gives analyzers a ``Pass.ReadFile`` that reads only the
files of the package under analysis.

.. contents::

readfile_test
-------------

Verifies that a package with a function marked ``//go:fix inline`` builds with
the `inline`_ analyzer, which reads source files through ``pass.ReadFile``, and
that the analyzer reports a call to such a function when it is declared in a
package that nogo runs on in facts-only mode. Also verifies that
``pass.ReadFile`` reads the package's own files and refuses a file outside the
package.
