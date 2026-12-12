# Copyright 2014 The Bazel Authors. All rights reserved.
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

load(
    "@bazel_skylib//lib:collections.bzl",
    "collections",
)
load(
    "//go/private:common.bzl",
    "GO_TOOLCHAIN_LABEL",
    "count_group_matches",
    "has_shared_lib_extension",
)
load(
    "//go/private:mode.bzl",
    "LINKMODE_C_SHARED",
    "LINKMODE_NORMAL",
    "LINKMODE_PLUGIN",
    "LINKMODE_SHARED",
    "extld_from_cc_toolchain",
    "extldflags_from_cc_toolchain",
)
load(
    "//go/private:rpath.bzl",
    "rpath",
)
load("//go/private:sdk.bzl", "parse_version")

def _format_archive(d):
    return "{}={}={}".format(d.label, d.importmap, d.file.path)

def _format_package_metadata(d):
    if not d._package_metadata:
        return None
    return "{}={}".format(d.importmap, d._package_metadata.path)

def _format_imports(d, main_archive_file):
    if d.file == main_archive_file:
        return None
    return "{}={}".format(d.importmap, d._imports.path)

def emit_link(
        go,
        archive = None,
        test_archives = [],
        executable = None,
        gc_linkopts = [],
        version_file = None,
        info_file = None,
        exec_group = None,
        buildinfo_main_package_path = None,
        buildinfo_module_metadata = None,
        _godebug_directives = None):
    """See go/toolchains.rst#link for full documentation."""

    if archive == None:
        fail("archive is a required parameter")
    if executable == None:
        fail("executable is a required parameter")
    if buildinfo_main_package_path == None:
        buildinfo_main_package_path = archive.data.importpath
    if buildinfo_module_metadata == None:
        buildinfo_module_metadata = getattr(archive.data, "_package_metadata", None)

    # Exclude -lstdc++ from link options. We don't want to link against it
    # unless we actually have some C++ code. _cgo_codegen will include it
    # in archives via CGO_LDFLAGS if it's needed.
    extldflags = [f for f in extldflags_from_cc_toolchain(go) if f not in ("-lstdc++", "-lc++", "-static")]

    if go.coverage_enabled:
        extldflags.append("--coverage")
    if go.mode.linkmode == LINKMODE_C_SHARED and go.mode.goos in ("darwin", "ios"):
        # The Go linker doesn't pass -install_name, so ld64 would use the
        # execroot-relative output path as the install name. Binaries linking
        # against the dylib record that path and fail to load it at runtime.
        # Match Bazel's C++ rules, which use @rpath/<basename> together with the
        # rpaths they add to dependents. This comes before user-provided
        # -extldflags so that those can still override it.
        # TODO: C++ toolchains already emit this flag via their
        # set_install_name feature when the runtime_solib_name variable is set,
        # but cc_common.create_link_variables doesn't allow setting it. Pass
        # variables_extension = {"runtime_solib_name": ...} instead of
        # hardcoding the flag once it does (requires Bazel 9 and
        # https://github.com/bazelbuild/rules_cc/pull/982).
        extldflags.append("-Wl,-install_name,@rpath/" + executable.basename)
    gc_linkopts = gc_linkopts + go.mode.gc_linkopts
    gc_linkopts, extldflags = _extract_extldflags(gc_linkopts, extldflags)
    builder_args = go.builder_args(go, "link")
    tool_args = go.tool_args(go)

    # use ar tool from cc toolchain if cc toolchain provides it
    if go.cgo_tools and go.cgo_tools.ar_path and go.cgo_tools.ar_path.endswith("ar"):
        tool_args.add("-extar", go.cgo_tools.ar_path)

    # Add in any mode specific behaviours
    if go.mode.race:
        builder_args.add("-race")
        tool_args.add("-race")
    if go.mode.msan:
        builder_args.add("-msan")
        tool_args.add("-msan")

    if go.mode.pure:
        tool_args.add("-linkmode", "internal")
    else:
        extld = extld_from_cc_toolchain(go)
        tool_args.add_all(extld)
        if extld and (go.static_link or
                      go.mode.race or
                      go.mode.linkmode != LINKMODE_NORMAL or
                      go.mode.goos == "windows" and go.mode.msan):
            # Force external linking for the following conditions:
            # * Mode is static but not pure: -static must be passed to the C
            #   linker if the binary contains cgo code. See #2168, #2216.
            # * Non-normal build mode: may not be strictly necessary, especially
            #   for modes like "pie".
            # * Race or msan build for Windows: Go linker has pairwise
            #   incompatibilities with mingw, and we get link errors in race mode.
            #   Using the C linker avoids that. Race and msan always require a
            #   a C toolchain. See #2614.
            # * Linux race builds: we get linker errors during build with Go's
            #   internal linker. For example, when using zig cc v0.10
            #   (clang-15.0.3):
            #
            #       runtime/cgo(.text): relocation target memset not defined
            tool_args.add("-linkmode", "external")

    if go.static_link:
        extldflags.append("-static")
    if go.mode.linkmode != LINKMODE_NORMAL:
        builder_args.add("-buildmode", go.mode.linkmode)
    if go.mode.linkmode == LINKMODE_PLUGIN:
        tool_args.add("-pluginpath", archive.data.importpath)

    arcs = depset(
        test_archives + ([go.coverdata.data] if go.coverage_enabled and go.coverdata else []),
        transitive = [d.transitive for d in archive.direct],
    )

    all_archive_data = depset(test_archives, transitive = [archive.transitive])
    buildinfo_link_inputs = depset(
        direct = [
            metadata
            for archive_data in test_archives
            for metadata in [getattr(archive_data, "_package_metadata", None)]
            if metadata
        ] + [archive_data._imports for archive_data in test_archives],
        transitive = [getattr(archive, "_buildinfo_link_inputs", depset())],
    )

    builder_args.add_all(arcs, before_each = "-arc", map_each = _format_archive)
    builder_args.add_all(all_archive_data, before_each = "-package_metadata", map_each = _format_package_metadata)
    builder_args.add_all(
        all_archive_data,
        before_each = "-imports",
        map_each = lambda d: _format_imports(d, archive.data.file),
        allow_closure = True,
    )
    builder_args.add("-package_list", go.sdk.package_list)
    if go.coverage_enabled:
        builder_args.add("-cover")

    # Build a list of rpaths for dynamic libraries we need to find.
    # rpaths are relative paths from the binary to directories where libraries
    # are stored. Binaries that require these will only work when installed in
    # the bazel execroot. Most binaries are only dynamically linked against
    # system libraries though.
    cgo_rpaths = sorted(collections.uniq([
        f
        for d in archive.cgo_deps.to_list()
        if has_shared_lib_extension(d.basename)
        for f in rpath.flags(go, d, executable = executable)
    ]))
    extldflags.extend(cgo_rpaths)

    # Process x_defs, and record whether stamping is used.
    stamp_x_defs_volatile = False
    stamp_x_defs_stable = False
    for k, v in archive.x_defs.items():
        builder_args.add("-X", "%s=%s" % (k, v))
        if go.mode.stamp:
            stable_vars_count = (count_group_matches(v, "{STABLE_", "}") +
                                 v.count("{BUILD_EMBED_LABEL}") +
                                 v.count("{BUILD_USER}") +
                                 v.count("{BUILD_HOST}"))
            if stable_vars_count > 0:
                stamp_x_defs_stable = True
            if count_group_matches(v, "{", "}") != stable_vars_count:
                stamp_x_defs_volatile = True

    # Stamping support
    stamp_inputs = []
    if stamp_x_defs_stable:
        stamp_inputs.append(info_file)
    if stamp_x_defs_volatile:
        stamp_inputs.append(version_file)
    if stamp_inputs:
        builder_args.add_all(stamp_inputs, before_each = "-stamp")

    builder_args.add("-o", executable)
    builder_args.add("-main", archive.data.file)
    builder_args.add("-main_package_path", buildinfo_main_package_path)
    builder_args.add("-main_imports", archive.data._imports)
    if buildinfo_module_metadata:
        builder_args.add("-main_module_metadata", buildinfo_module_metadata)
    builder_args.add("-p", archive.data.importmap)

    # Like the go command, which does so for every main package, set the default GODEBUG from the
    # main module's go.mod or go.work file (the root module's go_sdk.from_file) and the //go:debug
    # directives of the main package, or of the package under test and its test files. The SDK
    # that links the binary knows which settings exist and which changed after the go version.
    # SDKs before Go 1.21 have no such table and no GODEBUG defaults.
    godebug_inputs = []
    if go.sdk.godebugs_table and go.mode.linkmode != LINKMODE_SHARED:
        if _godebug_directives == None:
            _godebug_directives = [getattr(archive.data, "_godebug_directives", None)]
        godebug_inputs.append(go.sdk.godebugs_table)
        builder_args.add("-godebug_table", go.sdk.godebugs_table)
        if go.godebug and go.godebug.go_version:
            builder_args.add("-godebug_go_version", go.godebug.go_version)
            builder_args.add_all(go.godebug.godebugs, before_each = "-godebug")
        for directives in _godebug_directives:
            if directives:
                godebug_inputs.append(directives)
                builder_args.add("-godebug_directives", directives)
    tool_args.add_all(gc_linkopts)
    tool_args.add_all(go.toolchain.flags.link)

    sdk_version = parse_version(go.sdk.version)
    if go.mode.goos == "darwin" and sdk_version and sdk_version[:2] >= (1, 27) and go.macos_minimum_os:
        tool_args.add("-macos", go.macos_minimum_os)

    if go.mode.strip:
        tool_args.add("-s", "-w")
    tool_args.add_joined("-extldflags", extldflags, join_with = " ")

    inputs_direct = stamp_inputs + godebug_inputs + [go.sdk.package_list]
    if buildinfo_module_metadata:
        inputs_direct.append(buildinfo_module_metadata)
    if go.coverage_enabled and go.coverdata:
        inputs_direct.append(go.coverdata.data.file)
    inputs_transitive = [
        archive.libs,
        archive.cgo_deps,
        archive.cgo_link_inputs,
        go.stdlib.cgo_link_inputs,
        go.cc_toolchain_files,
        go.sdk.tools,
        go.stdlib.libs,
        buildinfo_link_inputs,
    ]
    inputs = depset(direct = inputs_direct, transitive = inputs_transitive)

    go.actions.run(
        inputs = inputs,
        outputs = [executable],
        mnemonic = "GoLink",
        executable = go.toolchain._builder,
        arguments = [builder_args, "--", tool_args],
        env = go.env,
        toolchain = GO_TOOLCHAIN_LABEL,
        exec_group = exec_group,
    )

def _extract_extldflags(gc_linkopts, extldflags):
    """Extracts -extldflags from gc_linkopts and combines them into a single list.

    Args:
      gc_linkopts: a list of flags passed in through the gc_linkopts attributes.
        ctx.expand_make_variables should have already been applied. -extldflags
        may appear multiple times in this list.
      extldflags: a list of flags to be passed to the external linker.

    Return:
      A tuple containing the filtered gc_linkopts with external flags removed,
      and a combined list of external flags. Each string in the returned
      extldflags list may contain multiple flags, separated by whitespace.
    """
    filtered_gc_linkopts = []
    is_extldflags = False
    skip_next = False

    for i, opt in enumerate(gc_linkopts):
        if skip_next:
            skip_next = False
            continue

        if is_extldflags:
            if opt == "-Wl" and i + 1 < len(gc_linkopts):
                # Merge '-Wl,' and next value
                extldflags.append("-Wl," + gc_linkopts[i + 1])
                skip_next = True
            else:
                extldflags.append(opt)
            is_extldflags = False
        elif opt == "-extldflags":
            is_extldflags = True
        else:
            filtered_gc_linkopts.append(opt)
    return filtered_gc_linkopts, extldflags
