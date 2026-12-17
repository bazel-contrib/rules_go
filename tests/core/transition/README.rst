Misc configuration transition tests
===================================

.. _go_binary: /docs/go/core/rules.md#_go_binary
.. _go_test: /docs/go/core/rules.md#_go_test

Tests that check that configuration transitions for `go_binary`_ and `go_test`_
are working correctly.

Most tests for specific attributes are in other directories, for example,
``c_linkmodes``, ``cross``, ``nogo``, ``race``. This directory covers
transition-related stuff that doesn't fit anywhere else.

cmdline_test
------------
Tests that build settings can be set with flags on the command line. The test
builds a target with and without a command line flag and verifies the output
is different.

tags_subset_test
----------------
Tests that a target can depend on a library that a transition builds with a
subset of the target's tags, as done by transitions that drop tags a library's
transitive closure doesn't read.

extra_dep_tag_test and dep_gc_goopts_test
-----------------------------------------
Tests that analysis fails if a dependency is built with a tag the dependent
lacks or differs from it in a setting other than tags.
