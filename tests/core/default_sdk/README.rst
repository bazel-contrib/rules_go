Default Go SDK
==============

default_sdk_test
----------------
Verifies that the default Go SDK, which builds this test, is the version that
rules_go's ``go.mod`` names in its ``toolchain`` directive, or in its ``go``
directive if it has no ``toolchain`` directive, so the version in
``MODULE.bazel`` cannot drift from ``go.mod``.
