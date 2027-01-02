Nogo Bzlmod configuration
==================

.. _nogo: /go/nogo.rst
.. _Bzlmod: /docs/go/core/bzlmod.md

Tests that verify nogo_ works when configured from ``MODULE.bazel``.

.. contents::

includes_excludes_test
-----------

Verifies that `go_library`_ targets can be built in default configurations with
nogo with includes and excludes being honored.

repo_mapping_test
-----------------

Verifies that a nogo is used, and doesn't cause a dependency cycle, if the label
it is registered with names the no-op nogo of rules_go when it is resolved with
the repository mapping of rules_go.
