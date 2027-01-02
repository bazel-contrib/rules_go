go_download_sdk
===============

go_download_sdk_test
--------------------
Verifies that ``go_downlaod_sdk`` can be used to download a specific version
or a set of archives for various platforms.

binary_wrapper_test
-------------------
Verifies that the bootstrap wrapper on Linux can run a symlinked Go executable
with an empty ``PATH`` (`#4853 <https://github.com/bazel-contrib/rules_go/issues/4853>`_).
It also verifies that the wrapper puts ``HOME`` in the directory of its
outputs, which stays writable in Bazel's hermetic linux-sandbox
(`#4863 <https://github.com/bazel-contrib/rules_go/pull/4863>`_).
