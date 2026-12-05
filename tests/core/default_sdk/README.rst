Default Go SDK
==============

default_sdk_test
----------------
Verifies that the default Go SDK, which builds this test, is the version that
the ``toolchain`` directive of rules_go's ``go.mod`` names, so the version in
``MODULE.bazel`` cannot drift from ``go.mod``.
