load("@bazel_skylib//lib:unittest.bzl", "analysistest", "asserts", "unittest")
load("//go/private:extensions.bzl", "select_host_compatible_toolchain")
load("//go/private:sdk.bzl", "fips_snapshot_import_paths", "go_toolchains_build_file_content", "go_toolchains_single_definition")
load("//go/private/rules:sdk.bzl", "package_list")

def _go_toolchains_single_definition_with_version_test(ctx):
    env = unittest.begin(ctx)

    result = go_toolchains_single_definition(
        ctx = None,
        prefix = "123_prefix_",
        goos = "linux",
        goarch = "amd64",
        sdk_repo = "sdk_repo",
        sdk_type = "download",
        sdk_version = "1.20.2rc1",
    )
    asserts.equals(env, [], result.loads)
    asserts.equals(env, [
        """
_123_PREFIX_MAJOR_VERSION = "1"
_123_PREFIX_MINOR_VERSION = "20"
_123_PREFIX_PATCH_VERSION = "2"
_123_PREFIX_PRERELEASE_SUFFIX = "rc1"
""",
        """declare_bazel_toolchains(
    prefix = "123_prefix_",
    go_toolchain_repo = "@sdk_repo",
    exec_goarch = "amd64",
    exec_goos = "linux",
    major = _123_PREFIX_MAJOR_VERSION,
    minor = _123_PREFIX_MINOR_VERSION,
    patch = _123_PREFIX_PATCH_VERSION,
    prerelease = _123_PREFIX_PRERELEASE_SUFFIX,
    sdk_name = "sdk_repo",
    sdk_type = "download",
)
""",
    ], result.chunks)

    return unittest.end(env)

go_toolchains_single_definition_with_version_test = unittest.make(_go_toolchains_single_definition_with_version_test)

def _go_toolchains_single_definition_without_version_test(ctx):
    env = unittest.begin(ctx)

    result = go_toolchains_single_definition(
        ctx = None,
        prefix = "123_prefix_",
        goos = "linux",
        goarch = "amd64",
        sdk_repo = "sdk_repo",
        sdk_type = "download",
        sdk_version = None,
    )
    asserts.equals(env, ["""load(
    "@sdk_repo//:version.bzl",
    _123_PREFIX_MAJOR_VERSION = "MAJOR_VERSION",
    _123_PREFIX_MINOR_VERSION = "MINOR_VERSION",
    _123_PREFIX_PATCH_VERSION = "PATCH_VERSION",
    _123_PREFIX_PRERELEASE_SUFFIX = "PRERELEASE_SUFFIX",
)
"""], result.loads)
    asserts.equals(env, [
        """declare_bazel_toolchains(
    prefix = "123_prefix_",
    go_toolchain_repo = "@sdk_repo",
    exec_goarch = "amd64",
    exec_goos = "linux",
    major = _123_PREFIX_MAJOR_VERSION,
    minor = _123_PREFIX_MINOR_VERSION,
    patch = _123_PREFIX_PATCH_VERSION,
    prerelease = _123_PREFIX_PRERELEASE_SUFFIX,
    sdk_name = "sdk_repo",
    sdk_type = "download",
)
""",
    ], result.chunks)

    return unittest.end(env)

go_toolchains_single_definition_without_version_test = unittest.make(_go_toolchains_single_definition_without_version_test)

def _fips_snapshot_import_paths_test(ctx):
    env = unittest.begin(ctx)

    asserts.equals(
        env,
        [
            "crypto/internal/fips140/v1.0.0-c2097c7c",
            "crypto/internal/fips140/v1.0.0-c2097c7c/aes",
            "crypto/internal/fips140/v1.0.0-c2097c7c/aes/gcm",
            "crypto/internal/fips140/v1.0.0-c2097c7c/sha256",
        ],
        fips_snapshot_import_paths(
            [
                "sha256/sha256.go",
                "aes/gcm/gcm_asm.go",
                "aes/aes.go",
                "aes/cbc.go",
                "cast.go",
            ],
            "v1.0.0-c2097c7c",
        ),
    )
    asserts.equals(env, [], fips_snapshot_import_paths([], "v1.0.0-c2097c7c"))

    return unittest.end(env)

fips_snapshot_import_paths_test = unittest.make(_fips_snapshot_import_paths_test)

def _package_list_fips_out_test_impl(ctx):
    env = analysistest.begin(ctx)

    contents = {
        action.outputs.to_list()[0].basename: action.content
        for action in analysistest.target_actions(env)
    }
    asserts.equals(env, "a/x\nb\n", contents["sdk_tests_fips_packages.txt"])
    asserts.equals(env, "a/x\nb\n", contents["sdk_tests_packages.txt"])

    return analysistest.end(env)

package_list_fips_out_test = analysistest.make(_package_list_fips_out_test_impl)

def _fake_repository_ctx(os_name, os_arch):
    return struct(os = struct(name = os_name, arch = os_arch))

def _hub_content(host_os_name, host_os_arch):
    return go_toolchains_build_file_content(
        _fake_repository_ctx(host_os_name, host_os_arch),
        prefixes = ["0000_", "0001_", "0002_"],
        geese = ["", "linux", "darwin"],
        goarchs = ["", "amd64", "arm64"],
        sdk_repos = ["sdk", "sdk_linux_amd64", "sdk_darwin_arm64"],
        sdk_types = ["remote", "remote", "remote"],
        sdk_versions = ["1.23.0", "1.23.0", "1.23.0"],
        host_shadowed = [1, 2],
    )

def _go_toolchains_build_file_content_drops_host_shadowed_test(ctx):
    env = unittest.begin(ctx)

    linux = _hub_content("linux", "amd64")
    asserts.true(env, "go_toolchain_repo = \"@sdk\"" in linux)
    asserts.false(env, "@sdk_linux_amd64" in linux, "the host's own SDK must not be registered next to the generic one")
    asserts.true(env, "@sdk_darwin_arm64" in linux)

    mac = _hub_content("mac os x", "aarch64")
    asserts.true(env, "go_toolchain_repo = \"@sdk\"" in mac)
    asserts.true(env, "@sdk_linux_amd64" in mac)
    asserts.false(env, "@sdk_darwin_arm64" in mac, "the host's own SDK must not be registered next to the generic one")

    return unittest.end(env)

go_toolchains_build_file_content_drops_host_shadowed_test = unittest.make(_go_toolchains_build_file_content_drops_host_shadowed_test)

def _select_host_compatible_toolchain_test(ctx):
    env = unittest.begin(ctx)

    toolchains = ["@windows//:root", "@linux//:root", "@any//:root"]
    geese = ["windows", "linux", ""]
    goarchs = ["amd64", "amd64", ""]
    asserts.equals(env, "@linux//:root", select_host_compatible_toolchain(toolchains, geese, goarchs, "linux", "amd64"))
    asserts.equals(env, "@any//:root", select_host_compatible_toolchain(toolchains, geese, goarchs, "darwin", "arm64"))
    asserts.equals(env, None, select_host_compatible_toolchain(toolchains[:2], geese[:2], goarchs[:2], "darwin", "arm64"))

    return unittest.end(env)

select_host_compatible_toolchain_test = unittest.make(_select_host_compatible_toolchain_test)

def sdk_test_suite():
    package_list(
        name = "sdk_tests_package_list",
        out = "sdk_tests_packages.txt",
        fips_out = "sdk_tests_fips_packages.txt",
        fips_packages = ["b", "a/x"],
        root_file = "sdk_tests.bzl",
        tags = ["manual"],
    )

    package_list_fips_out_test(
        name = "package_list_fips_out_test",
        target_under_test = ":sdk_tests_package_list",
    )

    unittest.suite(
        "sdk_tests",
        go_toolchains_single_definition_with_version_test,
        go_toolchains_single_definition_without_version_test,
        fips_snapshot_import_paths_test,
        go_toolchains_build_file_content_drops_host_shadowed_test,
        select_host_compatible_toolchain_test,
    )
