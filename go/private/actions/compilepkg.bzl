# Copyright 2019 The Bazel Authors. All rights reserved.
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

load("//go/private:common.bzl", "GO_TOOLCHAIN_LABEL", "SUPPORTS_PATH_MAPPING_REQUIREMENT")
load(
    "//go/private:mode.bzl",
    "link_mode_arg",
)
load("//go/private:sdk.bzl", "parse_version")
load("//go/private/actions:utils.bzl", "path_mapping_action_settings", "quote_opts")

def _archive(v):
    importpaths = [v.data.importpath]
    importpaths.extend(v.data.importpath_aliases)
    return "{}={}={}".format(
        ":".join(importpaths),
        v.data.importmap,
        v.data.export_file.path if v.data.export_file else v.data.file.path,
    )

def _facts(v):
    facts_file = v.data.facts_file
    if not facts_file:
        return None
    importpaths = [v.data.importpath]
    importpaths.extend(v.data.importpath_aliases)
    return "{}={}={}".format(
        ":".join(importpaths),
        v.data.importmap,
        facts_file.path,
    )

def _embedroot_arg(src):
    return src.root.path

def _embedlookupdir_arg(src):
    root_relative = src.dirname[len(src.root.path):]
    if root_relative.startswith("/"):
        root_relative = root_relative[1:]
    return root_relative

def emit_compilepkg(
        go,
        sources = None,
        cover = None,
        embedsrcs = [],
        importpath = "",
        importmap = "",
        archives = [],
        headers = depset(),
        cgo = False,
        cgo_inputs = depset(),
        cgo_out_dir = None,
        cppopts = [],
        copts = [],
        cxxopts = [],
        objcopts = [],
        objcxxopts = [],
        ldflags = None,
        out_lib = None,
        out_export = None,
        out_imports = None,
        out_facts = None,
        out_diagnostics = None,
        out_nogo_validation = None,
        nogo = None,
        out_cgo_export_h = None,
        gc_goopts = [],
        testfilter = None,  # TODO: remove when test action compiles packages
        recompile_internal_deps = [],
        is_external_pkg = False):
    """Compiles a complete Go package."""
    if sources == None:
        fail("sources is a required parameter")
    if out_lib == None:
        fail("out_lib is a required parameter")
    if out_imports == None:
        fail("out_imports is a required parameter")

    have_nogo = nogo != None and nogo.executable != None
    if have_nogo != (out_facts != None):
        fail("nogo must be specified if and only if out_facts is specified", nogo)
    if have_nogo != (out_diagnostics != None):
        fail("nogo must be specified if and only if out_diagnostics is specified", nogo)

    if cover and go.coverdata:
        archives = archives + [go.coverdata]

    sdk = go.sdk
    inputs_direct = (sources + embedsrcs + [sdk.package_list, go.toolchain._pack] +
                     [archive.data.export_file for archive in archives])
    inputs_transitive = [sdk.headers, sdk.tools, go.stdlib.libs, headers]
    outputs = [out_lib, out_imports]

    # With pipelined compilation, a separate action writes only the export
    # data, so that dependent packages can be compiled while this package's
    # function bodies are still being compiled. The compiler writes the export
    # data before compiling function bodies since Go 1.28.
    sdk_version = parse_version(sdk.version)
    pipelined = (
        go.pipelined_compilation and
        not cgo and
        sdk_version != None and
        sdk_version[:2] >= (1, 28)
    )
    if not pipelined:
        outputs.append(out_export)

    shared_args = go.builder_args(go)
    shared_args.add_all(sources, before_each = "-src")

    compile_args = go.tool_args(go)
    compile_args.add("-pack", go.toolchain._pack)
    compile_args.add_all(embedsrcs, before_each = "-embedsrc", expand_directories = False)
    compile_args.add_all(
        sources + [out_lib] + embedsrcs,
        map_each = _embedroot_arg,
        before_each = "-embedroot",
        uniquify = True,
        expand_directories = False,
    )
    compile_args.add_all(
        sources + [out_lib],
        map_each = _embedlookupdir_arg,
        before_each = "-embedlookupdir",
        uniquify = True,
        expand_directories = False,
    )

    if cover and go.coverdata:
        # Always use atomic mode as the "runtime/coverage" APIs require it.
        cover_mode = "atomic"
        shared_args.add("-cover_mode", cover_mode)
        compile_args.add("-cover_format", go.mode.cover_format)
        compile_args.add_all(cover, before_each = "-cover")

    shared_args.add_all(archives, before_each = "-arc", map_each = _archive)
    if recompile_internal_deps:
        shared_args.add_all(recompile_internal_deps, before_each = "-recompile_internal_deps")
    if importpath:
        shared_args.add("-importpath", importpath)
    else:
        shared_args.add("-importpath", go.label.name)
    if importmap:
        shared_args.add("-p", importmap)
    shared_args.add("-package_list", sdk.package_list)

    out_args = go.actions.args()
    out_args.add("-lo", out_lib)
    if not pipelined:
        out_args.add("-o", out_export)
    out_args.add("-imports", out_imports)
    if out_cgo_export_h:
        out_args.add("-cgoexport", out_cgo_export_h)
        outputs.append(out_cgo_export_h)
    if testfilter:
        shared_args.add("-testfilter", testfilter)

    link_mode_flag = link_mode_arg(go.mode)

    gc_flags = gc_goopts + go.mode.gc_goopts
    if go.mode.race:
        gc_flags.append("-race")
    if go.mode.msan:
        gc_flags.append("-msan")
    if go.mode.debug:
        gc_flags.extend(["-N", "-l"])
    gc_flags.extend(go.toolchain.flags.compile)
    if link_mode_flag:
        gc_flags.append(link_mode_flag)
    compile_args.add("-gcflags", quote_opts(gc_flags))

    if link_mode_flag:
        compile_args.add("-asmflags", link_mode_flag)

    # cgo and the linker action don't support path mapping yet
    # TODO: Remove the second condition after https://github.com/bazelbuild/bazel/pull/21921.
    env, execution_requirements = path_mapping_action_settings(go, cgo)
    cgo_go_srcs = None
    if cgo:
        if cgo_out_dir:
            cgo_go_srcs = cgo_out_dir
            outputs.append(cgo_go_srcs)
            compile_args.add("-cgo_go_srcs", cgo_go_srcs.path)
        inputs_transitive.append(cgo_inputs)
        inputs_transitive.append(go.cc_toolchain_files)
        env["CC"] = go.cgo_tools.c_compiler_path
        if cppopts:
            compile_args.add("-cppflags", quote_opts(cppopts))
        if copts:
            compile_args.add("-cflags", quote_opts(copts))
        if cxxopts:
            compile_args.add("-cxxflags", quote_opts(cxxopts))
        if objcopts:
            compile_args.add("-objcflags", quote_opts(objcopts))
        if objcxxopts:
            compile_args.add("-objcxxflags", quote_opts(objcxxopts))

    if go.mode.pgoprofile:
        compile_args.add("-pgoprofile", go.mode.pgoprofile)
        inputs_direct.append(go.mode.pgoprofile)

    inputs = depset(inputs_direct, transitive = inputs_transitive)
    extra_args = [ldflags] if ldflags else []

    go.actions.run(
        inputs = inputs,
        outputs = outputs,
        mnemonic = "GoCompilePkgExternal" if is_external_pkg else "GoCompilePkg",
        executable = go.toolchain._builder,
        arguments = ["compilepkg", shared_args, compile_args, out_args] + extra_args,
        env = env,
        toolchain = GO_TOOLCHAIN_LABEL,
        execution_requirements = execution_requirements,
    )

    if pipelined:
        export_args = go.actions.args()
        export_args.add("-export_only")
        export_args.add("-o", out_export)
        go.actions.run(
            inputs = inputs,
            outputs = [out_export],
            mnemonic = "GoCompileExportExternal" if is_external_pkg else "GoCompileExport",
            executable = go.toolchain._builder,
            arguments = ["compilepkg", shared_args, compile_args, export_args] + extra_args,
            env = env,
            toolchain = GO_TOOLCHAIN_LABEL,
            execution_requirements = execution_requirements,
            progress_message = "Compiling export data for %{label}",
        )

    if have_nogo:
        _run_nogo(
            go,
            shared_args = shared_args,
            sources = sources,
            cgo_go_srcs = cgo_go_srcs,
            archives = archives,
            go_version = go.sdk.version,
            out_diagnostics = out_diagnostics,
            out_facts = out_facts,
            out_validation = out_nogo_validation,
            nogo = nogo,
        )

def _run_nogo(
        go,
        shared_args,
        *,
        sources,
        cgo_go_srcs,
        archives,
        go_version,
        out_diagnostics,
        out_facts,
        out_validation,
        nogo):
    """Runs nogo on Go source files, including those generated by cgo."""
    sdk = go.sdk

    inputs_direct = (sources + [sdk.package_list] +
                     [archive.data.facts_file for archive in archives if archive.data.facts_file] +
                     [archive.data.export_file for archive in archives])
    inputs_transitive = [sdk.tools, sdk.headers, go.stdlib.libs]
    outputs = [out_diagnostics, out_facts]

    nogo_args = go.tool_args(go)
    if cgo_go_srcs:
        inputs_direct.append(cgo_go_srcs)
        nogo_args.add_all([cgo_go_srcs], before_each = "-ignore_src")

    nogo_args.add_all(archives, before_each = "-facts", map_each = _facts)
    if not out_validation:
        # Since diagnostics are ignored, analyzers that don't generate facts can be skipped.
        nogo_args.add("-facts_only")
    nogo_args.add("-out_facts", out_facts)
    nogo_args.add_all("-out", [out_diagnostics], expand_directories = False)
    if go_version:
        # -go_version is the raw SDK version from go.sdk.version (for example
        # "1.24.3"), without the leading "go" prefix expected by go/types.
        # nogo_main.go normalizes it before type checking.
        nogo_args.add("-go_version", go_version)
    nogo_args.add("-nogo", nogo.executable)

    # This action runs nogo and produces the facts files for downstream nogo actions.
    # It is important that this action doesn't fail if nogo produces findings, which allows users
    # to get the nogo findings for all targets with --keep_going rather than stopping at the first
    # target with findings.
    # If nogo fails for any other reason, the action still fails, which allows users to debug their
    # analyzers with --sandbox_debug. Users can set debug = True on the nogo target to have it fail
    # on findings to get the same debugging experience as with other failures.
    go.actions.run(
        inputs = depset(inputs_direct, transitive = inputs_transitive),
        tools = [nogo],
        outputs = outputs,
        mnemonic = "RunNogo",
        executable = go.toolchain._builder,
        arguments = ["nogo", shared_args, nogo_args],
        env = go.env_for_path_mapping,
        toolchain = GO_TOOLCHAIN_LABEL,
        execution_requirements = SUPPORTS_PATH_MAPPING_REQUIREMENT,
        progress_message = "Running nogo on %{label}",
    )

    if out_validation:
        # This is a separate action that produces the validation output registered with Bazel. It
        # prints any nogo findings and, crucially, fails if there are any findings. This is necessary
        # to actually fail the build on nogo findings, which RunNogo doesn't do.
        validation_args = go.actions.args()
        validation_args.add("nogovalidation")
        validation_args.add(out_validation)
        validation_args.add_all([out_diagnostics], expand_directories = False)

        go.actions.run(
            inputs = [out_diagnostics],
            outputs = [out_validation],
            mnemonic = "ValidateNogo",
            executable = go.toolchain._builder,
            toolchain = GO_TOOLCHAIN_LABEL,
            arguments = [validation_args],
            execution_requirements = SUPPORTS_PATH_MAPPING_REQUIREMENT,
            progress_message = "Validating nogo output for %{label}",
        )
