load("@bazel_skylib//lib:structs.bzl", "structs")
load("//go:def.bzl", "GoInfo")

def _forward_go_library_impl(ctx):
    go_info = ctx.attr.library[GoInfo]
    if ctx.attr.importmap:
        go_info = GoInfo(**dict(structs.to_dict(go_info), importmap = ctx.attr.importmap))
    return [go_info]

forward_go_library = rule(
    implementation = _forward_go_library_impl,
    attrs = {
        "importmap": attr.string(),
        "library": attr.label(
            mandatory = True,
            providers = [GoInfo],
        ),
    },
    doc = "Returns the GoInfo of another Go library, optionally with another importmap.",
)
