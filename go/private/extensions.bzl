# Copyright 2023 The Bazel Authors. All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

load("//go/private:go_mod.bzl", "version_from_go_mod", "version_from_go_work")
load("//go/private:nogo.bzl", "DEFAULT_NOGO", "NOGO_DEFAULT_EXCLUDES", "NOGO_DEFAULT_INCLUDES", "go_register_nogo")
load("//go/private:sdk.bzl", "GOFIPS140_DOC", "detect_host_platform", "fetch_sdks_by_version", "go_download_sdk_rule", "go_host_sdk_rule", "go_multiple_toolchains", "go_wrap_sdk_rule", "parse_version", "version_less")

def host_compatible_toolchain_impl(ctx):
    ctx.file("BUILD.bazel")
    ctx.file("defs.bzl", content = """
HOST_COMPATIBLE_SDK = Label({})
""".format(repr(ctx.attr.toolchain)))

host_compatible_toolchain = repository_rule(
    implementation = host_compatible_toolchain_impl,
    attrs = {
        # We cannot use attr.label for the `toolchain` attribute since the module extension cannot
        # refer to the repositories it creates by their apparent repository names.
        "toolchain": attr.string(
            doc = "The apparent label of a `ROOT` file in the repository of a host compatible toolchain created by the `go_sdk` extension",
            mandatory = True,
        ),
    },
    doc = "An external repository to expose the first host compatible toolchain",
)

_COMMON_TAG_ATTRS = {
    "name": attr.string(),
    "goos": attr.string(),
    "goarch": attr.string(),
    "sdks": attr.string_list_dict(),
    "experiments": attr.string_list(
        doc = "Go experiments to enable via GOEXPERIMENT",
    ),
    "gofips140": attr.string(
        default = "off",
        doc = GOFIPS140_DOC,
    ),
    "urls": attr.string_list(default = ["https://dl.google.com/go/{}"]),
    "patches": attr.label_list(
        doc = "A list of patches to apply to the SDK after downloading it",
    ),
    "patch_strip": attr.int(
        default = 0,
        doc = "The number of leading path segments to be stripped from the file name in the patches.",
    ),
    "strip_prefix": attr.string(default = "go"),
    "experimental_build_compiler_from_source": attr.bool(
        default = False,
        doc = "Whether to bootstrap compiler tool binaries from source instead of using the prebuilt SDK compiler binaries.",
    ),
}

_download_tag = tag_class(
    doc = """Download a specific Go SDK at the optional GOOS, GOARCH, and version, from a customisable URL.  Optionally apply local customisations to the SDK by applying patches and setting experiments.""",
    attrs = _COMMON_TAG_ATTRS | {
        "version": attr.string(),
    },
)

_host_tag = tag_class(
    attrs = {
        "name": attr.string(),
        "version": attr.string(),
        "experiments": attr.string_list(
            doc = "Go experiments to enable via GOEXPERIMENT",
        ),
        "gofips140": attr.string(
            default = "off",
            doc = GOFIPS140_DOC,
        ),
    },
)

_nogo_tag = tag_class(
    attrs = {
        "nogo": attr.label(
            doc = "The nogo target to use when this module is the root module.",
        ),
        "includes": attr.label_list(
            default = NOGO_DEFAULT_INCLUDES,
            doc = """
A Go target is checked with nogo if its package matches at least one of the entries in 'includes'
and none of the entries in 'excludes'. By default, nogo is applied to all targets in the main
repository.

Uses the same format as 'visibility', i.e., every entry must be a label that ends with ':__pkg__' or
':__subpackages__'. As an exception to this rule, the special value ["all"] is allowed for 'includes'
and means that nogo should be applied to all Go targets, including those in all external
repositories.
""",
        ),
        "excludes": attr.label_list(
            default = NOGO_DEFAULT_EXCLUDES,
            doc = "See 'includes'.",
        ),
    },
)

_wrap_tag = tag_class(
    attrs = {
        "root_file": attr.label(
            mandatory = False,
            doc = "A file in the SDK root directory. Use to determine GOROOT.",
        ),
        "root_files": attr.string_keyed_label_dict(
            mandatory = False,
            doc = "A set of mappings from the host platform to a file in the SDK's root directory.",
        ),
        "version": attr.string(),
        "experiments": attr.string_list(
            doc = "Go experiments to enable via GOEXPERIMENT.",
        ),
        "gofips140": attr.string(
            default = "off",
            doc = GOFIPS140_DOC,
        ),
        "goos": attr.string(),
        "goarch": attr.string(),
    },
)

_legacy_sdk_registration_tag = tag_class(
    doc = """Register SDKs as rules_go did before this tag was added. Only honored in the root module.

By default, only the root module and rules_go register SDKs. rules_go's default SDKs are only registered if the root module doesn't register any SDK, and then use the highest Go version that rules_go and the `download` and `from_file` tags of all other modules request. The SDKs of a module are registered in the order in which their tags appear. With this tag, the SDKs of all modules and rules_go's default SDKs are registered with the versions their tags specify, and the SDKs of a module are registered by tag class, in the order `wrap`, `from_file`, `download` and `host`.""",
)

_from_file_tag = tag_class(
    doc = """Use a specific Go SDK version described by a `go.mod` or `go.work` file.  Optionally supply GOOS, GOARCH, and download from a customisable URL, and apply local patches or set experiments.""",
    attrs = _COMMON_TAG_ATTRS | {
        "go_mod": attr.label(
            doc = "The go.mod file to read the SDK version from.",
        ),
        "go_work": attr.label(
            doc = "The go.work file to read the SDK version from.",
        ),
    },
)

# A list of (goos, goarch) pairs that are commonly used for remote executors in cross-platform
# builds (where host != exec platform). By default, we register toolchains for all of these
# platforms in addition to the host platform.
_COMMON_EXEC_PLATFORMS = [
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
]

# This limit can be increased essentially arbitrarily, but doing so will cause a rebuild of all
# targets using any of these toolchains due to the changed repository name.
_MAX_NUM_TOOLCHAINS = 9999
_TOOLCHAIN_INDEX_PAD_LENGTH = len(str(_MAX_NUM_TOOLCHAINS))

def _go_sdk_impl(ctx):
    nogo = DEFAULT_NOGO
    nogo_includes = NOGO_DEFAULT_INCLUDES
    nogo_excludes = NOGO_DEFAULT_EXCLUDES
    for module in ctx.modules:
        if not module.is_root or not module.tags.nogo:
            continue
        if len(module.tags.nogo) > 1:
            # Make use of the special formatting applied to tags by fail.
            fail(
                "go_sdk.nogo: only one tag can be specified per module, got:\n",
                *[t for p in zip(module.tags.nogo, len(module.tags.nogo) * ["\n"]) for t in p]
            )
        nogo_tag = module.tags.nogo[0]
        nogo = nogo_tag.nogo
        nogo_includes = nogo_tag.includes
        nogo_excludes = nogo_tag.excludes

        # "all" is still processed into a Label instance, so we just check its name.
        if len(nogo_includes) == 1 and nogo_includes[0].name == "all":
            nogo_includes = ["all"]
        else:
            for scope in nogo_includes:
                _check_nogo_scope(scope, nogo_tag)
        for scope in nogo_excludes:
            _check_nogo_scope(scope, nogo_tag)
    go_register_nogo(
        name = "io_bazel_rules_nogo",
        nogo = str(nogo),
        # Go through canonical label literals to avoid a dependency edge on the packages in the
        # scope.
        includes = [str(l) for l in nogo_includes],
        excludes = [str(l) for l in nogo_excludes],
    )

    multi_version_module = {}
    for module in ctx.modules:
        if module.name in multi_version_module:
            multi_version_module[module.name] = True
        else:
            multi_version_module[module.name] = False

    host_detected_goos, host_detected_goarch = detect_host_platform(ctx)
    toolchains = []

    all_sdks_by_version = {}
    used_sdks_by_version = {}
    facts = getattr(ctx, "facts", {})

    def get_sdks_by_version_cached(version):
        # Avoid a download without a known digest in the SDK repo rule by fetching the SDKs filename
        # and digest here. When using a version of Bazel that supports module extension facts, this
        # info will be persisted in the lockfile, allowing for truly airgapped builds with an
        # up-to-date lockfile and download (formerly repository) cache.
        sdks = facts.get(version)
        if sdks == None:
            # Lazily fetch the information about all SDKs so that we avoid the download if the facts
            # already contain all the versions we care about. We take care to only do this once and
            # also accept failures to support airgapped builds: the user may have set sdk hashes on
            # all SDK repos they actually intend to use, but others (e.g., the default SDK added by
            # rules_go) trigger this path even if they would never be selected by toolchain
            # resolution. We must not break those builds.
            if not all_sdks_by_version:
                all_sdks_by_version.clear()
                all_sdks_by_version.update(fetch_sdks_by_version(ctx, allow_fail = True) or {
                    "fetch_failed_but_should_not_fetch_again_sentinel": [],
                })
            sdks = all_sdks_by_version.get(version)
        if sdks == None:
            # This is either caused by an invalid version or because we are in an airgapped build
            # and the version wasn't present in facts. Since we don't want to fail in the latter
            # case, we leave it to the repository rule to report a useful error message.
            return None
        used_sdks_by_version[version] = sdks
        return sdks

    legacy_sdk_registration = any([
        module.is_root and module.tags.legacy_sdk_registration
        for module in ctx.modules
    ])
    root_registers_sdks = any([
        module.is_root and (module.tags.wrap or module.tags.from_file or module.tags.download or module.tags.host)
        for module in ctx.modules
    ])

    # Only the root module and rules_go, which provides the default SDKs, get to register SDKs. This
    # matches the toolchain registration rules proposed in
    # https://github.com/bazelbuild/bazel/discussions/32428 and keeps SDKs that dependencies request
    # from adding toolchains that every configuration has to analyze. Instead, the Go versions that
    # dependencies request are minimum versions for the default SDKs, just like the go command
    # selects the highest Go version that any module in the build requires.
    default_sdk_min_version = None
    if not legacy_sdk_registration and not root_registers_sdks:
        default_sdk_min_version = _min_version_requested_by_deps(ctx)

    for module in ctx.modules:
        if not legacy_sdk_registration and not module.is_root and module.name != "rules_go":
            continue

        for index, wrap_tag in enumerate(module.tags.wrap):
            name = _default_go_sdk_name(
                module = module,
                multi_version = multi_version_module[module.name],
                tag_type = "wrap",
                index = index,
            )
            go_wrap_sdk_rule(
                name = name,
                root_file = wrap_tag.root_file,
                root_files = wrap_tag.root_files,
                version = wrap_tag.version,
                experiments = wrap_tag.experiments,
                gofips140 = wrap_tag.gofips140,
            )
            toolchains.append(struct(
                root = module.is_root,
                goos = wrap_tag.goos,
                goarch = wrap_tag.goarch,
                sdk_repo = name,
                sdk_type = "remote",
                sdk_version = wrap_tag.version,
                sort_key = _tag_sort_key(ctx, wrap_tag),
            ))

        additional_download_tags = []

        # If the module suggests to read the toolchain version from a `go.mod` or `go.work` file, use that.
        for index, from_file_tag in enumerate(module.tags.from_file):
            version = _version_from_file(ctx, from_file_tag)

            # Synthesize a `download` tag so we can reuse the selection logic below.
            download_tag = {
                key: getattr(from_file_tag, key)
                for key in dir(from_file_tag)
                if key not in ["go_mod", "go_work"]
            }
            download_tag["version"] = version
            additional_download_tags.append((_tag_sort_key(ctx, from_file_tag), struct(**download_tag)))

        download_tags = additional_download_tags + [
            (_tag_sort_key(ctx, download_tag), download_tag)
            for download_tag in module.tags.download
        ]
        for index, (sort_key, download_tag) in enumerate(download_tags):
            # SDKs without an explicit version are fetched even when not selected by toolchain
            # resolution. This is acceptable if brought in by the root module, but transitive
            # dependencies should not slow down the build in this way.
            if not module.is_root and not download_tag.version:
                fail("go_sdk.download: version must be specified in non-root module " + module.name)

            # SDKs with an explicit name are at risk of colliding with those from other modules.
            # This is acceptable if brought in by the root module as the user is responsible for any
            # conflicts that arise. rules_go itself provides "go_default_sdk".
            # TODO: Now that Gazelle relies on the go_host_compatible_sdk_label repo, remove the
            #       special case for "go_default_sdk". Users should migrate to @rules_go//go.
            if (not module.is_root and not module.name == "rules_go") and download_tag.name:
                fail("go_sdk.download: name must not be specified in non-root module " + module.name)

            version = download_tag.version
            if default_sdk_min_version and not module.is_root and module.name == "rules_go" and version and (
                version_less(parse_version(version), default_sdk_min_version.parsed)
            ):
                version = default_sdk_min_version.version

            name = download_tag.name or _default_go_sdk_name(
                module = module,
                multi_version = multi_version_module[module.name],
                tag_type = "download",
                index = index,
                goos = download_tag.goos or host_detected_goos,
                goarch = download_tag.goarch or host_detected_goarch,
            )

            _download_sdk(
                get_sdks_by_version = get_sdks_by_version_cached,
                name = name,
                goos = download_tag.goos,
                goarch = download_tag.goarch,
                version = version,
                download_tag = download_tag,
            )

            toolchains.append(struct(
                root = module.is_root,
                goos = download_tag.goos,
                goarch = download_tag.goarch,
                sdk_repo = name,
                sdk_type = "remote",
                sdk_version = version,
                sort_key = sort_key,
            ))

            # Additionally register SDKs for all common execution platforms, but only if the user
            # specified a version to prevent eager fetches.
            if version and not download_tag.goos and not download_tag.goarch:
                for goos, goarch in _COMMON_EXEC_PLATFORMS:
                    if goos == host_detected_goos and goarch == host_detected_goarch:
                        # We already added the host-compatible toolchain above.
                        continue

                    if download_tag.sdks and not "{}_{}".format(goos, goarch) in download_tag.sdks:
                        # The user supplied custom download links, but not for this tuple.
                        continue

                    default_name = _default_go_sdk_name(
                        module = module,
                        multi_version = multi_version_module[module.name],
                        tag_type = "download",
                        index = index,
                        goos = goos,
                        goarch = goarch,
                    )

                    _download_sdk(
                        get_sdks_by_version = get_sdks_by_version_cached,
                        name = default_name,
                        goos = goos,
                        goarch = goarch,
                        version = version,
                        download_tag = download_tag,
                    )

                    toolchains.append(struct(
                        root = module.is_root,
                        goos = goos,
                        goarch = goarch,
                        sdk_repo = default_name,
                        sdk_type = "remote",
                        sdk_version = version,
                        sort_key = sort_key,
                    ))

        for index, host_tag in enumerate(module.tags.host):
            # Dependencies can rely on rules_go providing a default remote SDK. They can also
            # configure a specific version of the SDK to use. However, they should not add a
            # dependency on the host's Go SDK.
            if not module.is_root:
                fail("go_sdk.host: cannot be used in non-root module {}, consider using use_extension(..., dev_dependency = True)".format(module.name))

            name = host_tag.name or _default_go_sdk_name(
                module = module,
                multi_version = multi_version_module[module.name],
                tag_type = "host",
                index = index,
            )
            go_host_sdk_rule(
                name = name,
                version = host_tag.version,
                experiments = host_tag.experiments,
                gofips140 = host_tag.gofips140,
            )

            toolchains.append(struct(
                root = module.is_root,
                goos = "",
                goarch = "",
                sdk_repo = name,
                sdk_type = "host",
                sdk_version = host_tag.version,
                sort_key = _tag_sort_key(ctx, host_tag),
            ))

    # SDKs are registered in the order in which their tags appear in the MODULE.bazel files. With
    # the legacy_sdk_registration tag or before Bazel 9.2.0, which added tag_sort_key, the SDKs of a
    # module are registered by tag class instead, in the order wrap, from_file, download and host.
    if hasattr(ctx, "tag_sort_key") and not legacy_sdk_registration:
        # sorted is stable, so the toolchains of a single download tag keep their order.
        toolchains = sorted(toolchains, key = lambda toolchain: toolchain.sort_key)

    # go_default_sdk, which rules_go registers, is always host compatible.
    first_host_compatible_toolchain = None
    for toolchain in toolchains:
        if (not toolchain.goos or toolchain.goos == host_detected_goos) and (not toolchain.goarch or toolchain.goarch == host_detected_goarch):
            first_host_compatible_toolchain = "@{}//:host_compatible_root_file".format(toolchain.sdk_repo)
            break
    host_compatible_toolchain(name = "go_host_compatible_sdk_label", toolchain = first_host_compatible_toolchain)
    if not legacy_sdk_registration and root_registers_sdks:
        # The SDKs of the root module replace rules_go's default SDKs. The repositories of the
        # default SDKs are still created as they may be referenced by name, e.g. @go_default_sdk.
        toolchains = [toolchain for toolchain in toolchains if toolchain.root]
    if len(toolchains) > _MAX_NUM_TOOLCHAINS:
        fail("more than {} go_sdk tags are not supported".format(_MAX_NUM_TOOLCHAINS))

    # Toolchains in a BUILD file are registered in the order given by name, not in the order they
    # are declared:
    # https://cs.opensource.google/bazel/bazel/+/master:src/main/java/com/google/devtools/build/lib/packages/Package.java;drc=8e41dce65b97a3d466d6b1e65005abc52a07b90b;l=156
    # We pad with an index that lexicographically sorts in the same order as if these toolchains
    # were registered using register_toolchains in their MODULE.bazel files.
    go_multiple_toolchains(
        name = "go_toolchains",
        prefixes = [
            _toolchain_prefix(index, toolchain.sdk_repo)
            for index, toolchain in enumerate(toolchains)
        ],
        geese = [toolchain.goos for toolchain in toolchains],
        goarchs = [toolchain.goarch for toolchain in toolchains],
        sdk_repos = [toolchain.sdk_repo for toolchain in toolchains],
        sdk_types = [toolchain.sdk_type for toolchain in toolchains],
        sdk_versions = [toolchain.sdk_version for toolchain in toolchains],
    )

    kwargs = {
        "reproducible": True,
    }

    # See get_sdks_by_version_cached above for details on these facts.
    if hasattr(ctx, "facts"):
        kwargs["facts"] = used_sdks_by_version
    return ctx.extension_metadata(**kwargs)

def _check_nogo_scope(scope, nogo_tag):
    # Validate that the scope references a valid, visible repository.
    # buildifier: disable=no-effect
    scope.repo_name
    if scope.name != "__pkg__" and scope.name != "__subpackages__":
        fail(
            "go_sdk.nogo: all entries in includes and excludes must end with ':__pkg__' or ':__subpackages__', got '{}' in".format(scope.name),
            nogo_tag,
        )

def _version_from_file(ctx, from_file_tag, use_toolchain_directive = True):
    if from_file_tag.go_mod and from_file_tag.go_work:
        fail("go_sdk.from_file: either go_mod or go_work must be specified, but not both")
    elif from_file_tag.go_mod:
        return version_from_go_mod(ctx, from_file_tag.go_mod, use_toolchain_directive = use_toolchain_directive)
    elif from_file_tag.go_work:
        return version_from_go_work(ctx, from_file_tag.go_work, use_toolchain_directive = use_toolchain_directive)
    else:
        fail("go_sdk.from_file: either go_mod or go_work must be specified")

def _min_version_requested_by_deps(ctx):
    """Returns the highest Go version requested by modules other than the root module and rules_go.

    The result is a struct with the version string and its parsed form, or None if no such module
    requests a version.
    """
    min_version = None
    for module in ctx.modules:
        if module.is_root or module.name == "rules_go":
            continue

        # Like the go command, only consider the go directive of dependencies: a toolchain directive
        # merely expresses a preference of the module's own developers.
        versions = [
            _version_from_file(ctx, from_file_tag, use_toolchain_directive = False)
            for from_file_tag in module.tags.from_file
        ]
        versions.extend([download_tag.version for download_tag in module.tags.download if download_tag.version])
        for version in versions:
            parsed = parse_version(version)
            if parsed == None:
                fail("go_sdk: invalid Go version '{}' requested by module {}".format(version, module.name))
            if len(parsed) == 3 and parsed[:2] >= (1, 21):
                # Starting with Go 1.21, "1.N" is a language version and the first release of it is
                # "1.N.0". Only the latter can be downloaded.
                version = "{}.{}.{}".format(*parsed)
            if not min_version or version_less(min_version.parsed, parsed):
                min_version = struct(version = version, parsed = parsed)
    return min_version

def _tag_sort_key(ctx, tag):
    if hasattr(ctx, "tag_sort_key"):
        return ctx.tag_sort_key(tag)
    return None

def _default_go_sdk_name(*, module, multi_version, tag_type, index, goos = None, goarch = None):
    # Keep the version and name of the root module out of the repository name if possible to
    # prevent unnecessary rebuilds when it changes.
    if goos and goarch:
        suffix = "_{}_{}".format(goos, goarch)
    elif not goos and not goarch:
        suffix = ""
    else:
        fail("goos and goarch must be specified together")
    return "{name}_{version}_{tag_type}_{index}{suffix}".format(
        # "main_" is not a valid module name and thus can't collide.
        name = "main_" if module.is_root else module.name,
        version = module.version if multi_version else "",
        tag_type = tag_type,
        index = index,
        suffix = suffix,
    )

def _toolchain_prefix(index, name):
    """Prefixes the given name with the index, padded with zeros to ensure lexicographic sorting.

    Examples:
      _toolchain_prefix(   2, "foo") == "_0002_foo_"
      _toolchain_prefix(2000, "foo") == "_2000_foo_"
    """
    return "_{}_{}_".format(_left_pad_zero(index, _TOOLCHAIN_INDEX_PAD_LENGTH), name)

def _left_pad_zero(index, length):
    if index < 0:
        fail("index must be non-negative")
    return ("0" * length + str(index))[-length:]

def _download_sdk(*, get_sdks_by_version, name, goos, goarch, version, download_tag):
    sdks = download_tag.sdks
    if version and not sdks:
        sdks = get_sdks_by_version(version)

    go_download_sdk_rule(
        name = name,
        goos = goos,
        goarch = goarch,
        sdks = sdks,
        experiments = download_tag.experiments,
        gofips140 = download_tag.gofips140,
        patches = download_tag.patches,
        patch_strip = download_tag.patch_strip,
        urls = download_tag.urls,
        version = version,
        strip_prefix = download_tag.strip_prefix,
        experimental_build_compiler_from_source = download_tag.experimental_build_compiler_from_source,
    )

go_sdk = module_extension(
    implementation = _go_sdk_impl,
    tag_classes = {
        "download": _download_tag,
        "host": _host_tag,
        "nogo": _nogo_tag,
        "wrap": _wrap_tag,
        "from_file": _from_file_tag,
        "legacy_sdk_registration": _legacy_sdk_registration_tag,
    },
    # The choice of a host-compatible SDK is expressed in repository rule attribute values and
    # depends on host OS and architecture.
    os_dependent = True,
    arch_dependent = True,
)
