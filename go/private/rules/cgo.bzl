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

load("@rules_cc//cc/common:cc_info.bzl", "CcInfo")
load(
    "//go/private:common.bzl",
    "get_versioned_shared_lib_extension",
    "has_shared_lib_extension",
    "has_simple_shared_lib_extension",
    "hdr_exts",
)
load(
    "//go/private:mode.bzl",
    "LINKMODES_EXECUTABLE",
    "LINKMODE_NORMAL",
    "extldflags_from_cc_toolchain",
    "runtime_libs_from_cc_toolchain",
)
load("//go/private/actions:utils.bzl", "quote_opts")

_CXX_SOURCE_EXTENSIONS = {
    "cc": None,
    "cpp": None,
    "cxx": None,
    "mm": None,
}

def _has_cxx_sources(srcs):
    for src in srcs:
        if src.extension in _CXX_SOURCE_EXTENSIONS:
            return True
    return False

def cgo_configure(go, srcs, cdeps, cppopts, copts, cxxopts, clinkopts):
    """cgo_configure returns the inputs and compile / link options
    that are required to build a cgo archive.

    Args:
        go: a GoContext.
        srcs: list of source files being compiled. Include options are added
            for the headers.
        cdeps: list of Targets for C++ dependencies. Include and link options
            may be added.
        cppopts: list of C preprocessor options for the library.
        copts: list of C compiler options for the library.
        cxxopts: list of C++ compiler options for the library.
        clinkopts: list of linker options for the library.

    Returns: a struct containing:
        inputs: depset of files that must be available for the build.
        deps: depset of files for dynamic libraries.
        runfiles: runfiles object for the C/C++ dependencies.
        cppopts: complete list of preprocessor options
        copts: complete list of C compiler options.
        cxxopts: complete list of C++ compiler options.
        objcopts: complete list of Objective-C compiler options.
        objcxxopts: complete list of Objective-C++ compiler options.
        ldflags: Args object containing complete C linker options.
    """
    if not go.cgo_tools:
        fail("Go toolchain does not support cgo")

    cppopts = list(cppopts)
    copts = go.cgo_tools.c_compile_options + copts
    cxxopts = go.cgo_tools.cxx_compile_options + cxxopts
    objcopts = go.cgo_tools.objc_compile_options + copts
    objcxxopts = go.cgo_tools.objcxx_compile_options + cxxopts
    toolchain_clinkopts = extldflags_from_cc_toolchain(go)
    runtime_libs = runtime_libs_from_cc_toolchain(go)
    needs_cxx_runtime = _has_cxx_sources(srcs)

    if go.mode.linkmode != LINKMODE_NORMAL:
        for opt_list in (copts, cxxopts, objcopts, objcxxopts):
            if "-fPIC" not in opt_list:
                opt_list.append("-fPIC")

    seen_includes = {}
    seen_quote_includes = {}
    seen_system_includes = {}
    have_hdrs = any([f.basename.endswith(ext) for f in srcs for ext in hdr_exts])
    if have_hdrs:
        # Add include paths for all sources so we can use include paths relative
        # to any source file or any header file. The go command requires all
        # sources to be in the same directory, but that's not necessarily the
        # case here.
        #
        # Use -I so either <> or "" includes may be used (same as go command).
        for f in srcs:
            _include_unique(cppopts, "-I", f.dirname, seen_includes)

    inputs_direct = []
    inputs_transitive = []
    deps_direct = []
    link_inputs_direct = []
    lib_opts = []
    runfiles = go._ctx.runfiles(collect_data = True)

    # Always include the sandbox as part of the build. Bazel does this, but it
    # doesn't appear in the CompilationContext.
    _include_unique(cppopts, "-iquote", ".", seen_quote_includes)
    for d in cdeps:
        runfiles = runfiles.merge(d.data_runfiles)
        if CcInfo in d:
            cc_transitive_headers = d[CcInfo].compilation_context.headers
            inputs_transitive.append(cc_transitive_headers)
            cc_libs, cc_link_flags, cc_additional_inputs = _cc_libs_and_flags(d)
            inputs_direct.extend(cc_libs)
            inputs_direct.extend(cc_additional_inputs)
            deps_direct.extend(cc_libs)
            link_inputs_direct.extend(cc_additional_inputs)
            cc_defines = d[CcInfo].compilation_context.defines.to_list()
            cppopts.extend(["-D" + define for define in cc_defines])
            cc_includes = d[CcInfo].compilation_context.includes.to_list()
            for inc in cc_includes:
                _include_unique(cppopts, "-I", inc, seen_includes)
            cc_quote_includes = d[CcInfo].compilation_context.quote_includes.to_list()
            for inc in cc_quote_includes:
                _include_unique(cppopts, "-iquote", inc, seen_quote_includes)
            cc_system_includes = d[CcInfo].compilation_context.system_includes.to_list()
            for inc in cc_system_includes:
                _include_unique(cppopts, "-isystem", inc, seen_system_includes)
            if hasattr(d[CcInfo].compilation_context, "external_includes"):
                for inc in d[CcInfo].compilation_context.external_includes.to_list():
                    _include_unique(cppopts, "-isystem", inc, seen_system_includes)
            for lib in cc_libs:
                lib_inputs, opts, flags = _cc_lib_link_options(go, lib)
                inputs_direct.extend(lib_inputs)
                lib_opts.extend(opts)
                clinkopts.extend(flags)
                if opts and lib.basename.endswith(".a"):
                    # Match cgo2's heuristic: static cdeps may need the C++ runtime.
                    needs_cxx_runtime = True
            clinkopts.extend(cc_link_flags)

        else:
            fail("unknown library has no cc provider: %s" % d.label)

    inputs = depset(direct = inputs_direct, transitive = inputs_transitive)
    deps = depset(direct = deps_direct)
    link_inputs = depset(direct = link_inputs_direct)

    # HACK: some C/C++ toolchains will ignore libraries (including dynamic libs
    # specified with -l flags) unless they appear after .o or .a files with
    # undefined symbols they provide. Put all the .a files from cdeps first,
    # so that we actually link with -lstdc++ and others.
    pre_runtime_clinkopts = lib_opts + toolchain_clinkopts

    # NOTE(#2545): avoid unnecessary dynamic link
    if "-static-libstdc++" in pre_runtime_clinkopts + clinkopts:
        pre_runtime_clinkopts = [
            option
            for option in pre_runtime_clinkopts
            if option not in ("-lstdc++", "-lc++")
        ]
        clinkopts = [
            option
            for option in clinkopts
            if option not in ("-lstdc++", "-lc++")
        ]

    ldflags = go.actions.args()
    ldflags.use_param_file("-param=%s")
    _add_ldflags(ldflags, pre_runtime_clinkopts)
    if needs_cxx_runtime:
        ldflags.add_all(runtime_libs, before_each = "-ldflags")
    _add_ldflags(ldflags, clinkopts)

    return struct(
        inputs = inputs,
        deps = deps,
        link_inputs = link_inputs,
        runfiles = runfiles,
        cppopts = cppopts,
        copts = copts,
        cxxopts = cxxopts,
        objcopts = objcopts,
        objcxxopts = objcxxopts,
        ldflags = ldflags,
    )

def _add_ldflags(args, opts):
    if opts:
        args.add("-ldflags", quote_opts(opts))

def cgo_links_malloc(go):
    """Returns whether a custom malloc is linked into binaries built in this mode.

    Like cc_binary, only executables link the malloc, and only with cgo, since no
    C code could call it otherwise.
    """
    return bool(go.cgo_tools) and not go.mode.pure and go.mode.linkmode in LINKMODES_EXECUTABLE

def cgo_malloc_dynamic_libs(malloc):
    """Returns the dynamic libraries of a custom malloc, which are runfiles."""
    libs, _, _ = _cc_libs_and_flags(malloc)
    return [lib for lib in libs if has_shared_lib_extension(lib.basename)]

def cgo_malloc_link_options(go, malloc, linked_libs):
    """Returns the linker options for linking a custom malloc into a binary.

    Like the malloc of a cc_binary, these options must come after all other C/C++
    libraries on the link command line: the malloc implementation then resolves the
    allocation calls of every other library, and its own dependencies follow it.

    Args:
        go: a GoContext.
        malloc: a Target providing CcInfo.
        linked_libs: depset of C/C++ library files that are already linked into the
            binary through cdeps.

    Returns: a struct containing:
        libs: list of library files to link.
        inputs: list of files the link action needs.
        extldflags: list of options for the external linker.
    """
    libs, link_flags, additional_inputs = _cc_libs_and_flags(malloc)
    alwayslink_libs = _alwayslink_libs(malloc)
    linked = {lib.path: True for lib in linked_libs.to_list()}
    lib_opts = []
    clinkopts = []
    needs_cxx_runtime = False
    for lib in libs:
        # Like cc_binary, link alwayslink libraries (such as tcmalloc) whole. Other
        # archives are repeated to resolve symbols the malloc uses.
        #
        # cdeps link alwayslink libraries as plain archives, so the ones they
        # already link are linked plainly again, because linking them whole would
        # define the objects already pulled in twice. Their objects that nothing
        # refers to are then dropped, unlike in cc_binary.
        whole_archive = lib.path in alwayslink_libs and lib.path not in linked
        _, opts, flags = _cc_lib_link_options(go, lib, whole_archive = whole_archive)
        lib_opts.extend(opts)
        clinkopts.extend(flags)
        if opts:
            needs_cxx_runtime = True
    runtime_libs = []
    runtime_opts = []
    if needs_cxx_runtime:
        runtime_libs = runtime_libs_from_cc_toolchain(go).to_list()
        runtime_opts = [lib.path for lib in runtime_libs] + _cxx_stdlib_link_opts(go)
    return struct(
        libs = libs,
        inputs = libs + additional_inputs + runtime_libs,
        extldflags = lib_opts + runtime_opts + clinkopts + link_flags,
    )

def _alwayslink_libs(target):
    """Returns the paths of the alwayslink static libraries of a CcInfo target.

    This uses the alwayslink bit rather than the .lo file extension of cc_library,
    since a cc_import can mark any static library as alwayslink.
    """
    paths = {}
    for li in target[CcInfo].linking_context.linker_inputs.to_list():
        for library_to_link in li.libraries:
            if not library_to_link.alwayslink:
                continue
            for lib in (library_to_link.static_library, library_to_link.pic_static_library):
                if lib != None:
                    paths[lib.path] = True
    return paths

def _cxx_stdlib_link_opts(go):
    """Returns the C++ standard library options of the C/C++ toolchain.

    The C++ standard library comes before the malloc on the link command line, so
    link it again after the malloc in case nothing else needs it. Keep its
    as-needed wrapping, so that it is only linked if the malloc uses C++.
    """
    toolchain_opts = extldflags_from_cc_toolchain(go)
    if "-static-libstdc++" in toolchain_opts:
        # NOTE(#2545): avoid unnecessary dynamic link
        return []
    opts = []
    for i, opt in enumerate(toolchain_opts):
        if opt not in ("-lstdc++", "-lc++"):
            continue
        if (i > 0 and i + 1 < len(toolchain_opts) and
            toolchain_opts[i - 1].startswith("-Wl,--push-state") and
            toolchain_opts[i + 1] == "-Wl,--pop-state"):
            opts.extend(toolchain_opts[i - 1:i + 2])
        else:
            opts.append(opt)
    return opts

def _cc_lib_link_options(go, lib, whole_archive = False):
    """Returns the options for linking a single C/C++ library file.

    Returns a tuple of extra inputs, options for static libraries, which must
    precede other link options, and other link options (dynamic libraries).
    """

    # If both static and dynamic variants are available, Bazel will only give
    # us the static variant. We'll get one file for each transitive dependency,
    # so the same file may appear more than once.
    if lib.basename.startswith("lib"):
        if has_simple_shared_lib_extension(lib.basename):
            # If the loader would be able to find the library using rpaths,
            # use -L and -l instead of hard coding the path to the library in
            # the binary. This gives users more flexibility. The linker will add
            # rpaths later. We can't add them here because they are relative to
            # the binary location, and we don't know where that is.
            libname = lib.basename[len("lib"):lib.basename.rindex(".")]
            return [lib], [], ["-L", lib.dirname, "-l", libname]
        extension = get_versioned_shared_lib_extension(lib.basename)
        if extension.startswith("so"):
            # With a versioned .so file, we must use the full filename,
            # otherwise the library will not be found by the linker.
            libname = ":%s" % lib.basename
            return [lib], [], ["-L", lib.dirname, "-l", libname]
        elif extension.startswith("dylib"):
            # A standard versioned dylib is named as libMagick.2.dylib, which is
            # treated as a simple shared library. Non-standard versioned dylibs such as
            # libclntsh.dylib.12.1, users have to create a unversioned symbolic link,
            # so it can be treated as a simple shared library too.
            return [], [], []

    if whole_archive:
        if go.mode.goos in ("darwin", "ios"):
            return [], ["-Wl,-force_load," + lib.path], []
        return [], ["-Wl,-whole-archive", lib.path, "-Wl,-no-whole-archive"], []
    return [], [lib.path], []

def _cc_libs_and_flags(target):
    # Copied from get_libs_for_static_executable in migration instructions
    # from bazelbuild/bazel#7036.
    libs = []
    flags = []
    additional_inputs = []
    for li in target[CcInfo].linking_context.linker_inputs.to_list():
        flags.extend(li.user_link_flags)
        additional_inputs.extend(li.additional_inputs)
        for library_to_link in li.libraries:
            if library_to_link.static_library != None:
                libs.append(library_to_link.static_library)
            elif library_to_link.pic_static_library != None:
                libs.append(library_to_link.pic_static_library)
            elif library_to_link.interface_library != None:
                libs.append(library_to_link.interface_library)
                if library_to_link.dynamic_library != None:
                    # On Linux, the interface library may be a linker script (e.g.
                    # "libfoo.so" containing GROUP(...)) that references the actual
                    # versioned dynamic library. The dynamic library must also be in
                    # the sandbox so the linker can resolve it (e.g. via -rpath-link).
                    # Add to additional_inputs (sandbox-only) rather than libs to
                    # avoid generating rpath entries for versioned .so files when many
                    # libraries are present (which causes "Argument list too long").
                    additional_inputs.append(library_to_link.dynamic_library)
            elif library_to_link.dynamic_library != None:
                libs.append(library_to_link.dynamic_library)
    return libs, flags, additional_inputs

def _include_unique(opts, flag, include, seen):
    if include in seen:
        return
    seen[include] = True
    opts.extend([flag, include])
