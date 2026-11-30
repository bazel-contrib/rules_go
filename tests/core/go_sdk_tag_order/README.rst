go_sdk tag order
================

go_sdk_tag_order_test
---------------------
Verifies that the ``go_sdk`` extension registers the SDKs of a module in the
order in which their tags appear across tag classes, and by tag class with
versions of Bazel that don't provide ``module_ctx.tag_sort_key``.
