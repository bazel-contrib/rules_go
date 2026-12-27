load(
    "@bazel_skylib//lib:shell.bzl",
    "shell",
)
load("//go/private:common.bzl", "SUPPORTS_PATH_MAPPING_REQUIREMENT")

def quote_opts(opts):
    return " ".join([shell.quote(opt) if " " in opt else opt for opt in opts])

def quote_cgo_flags(opts):
    """Joins options for a variable such as CGO_CFLAGS.

    The go command only accepts quotes around a whole option and has no way to
    escape them. See splitCgoFlags in go/tools/builders/flags.go.
    """
    return " ".join([_quote_cgo_flag(opt) for opt in opts])

def _quote_cgo_flag(opt):
    if not opt.startswith(("'", "\"")) and not any([c in opt for c in [" ", "\t", "\n", "\r"]]):
        return opt
    for quote in ["'", "\""]:
        if quote not in opt:
            return quote + opt + quote
    fail("The go command can't take an option with spaces and both kinds of quotes: " + opt)

def path_mapping_action_settings(go, cgo = False):
    """Returns the environment and execution requirements for a Go action."""
    if cgo or "local" in go._ctx.attr.tags:
        return go.env, {}
    return go.env_for_path_mapping, SUPPORTS_PATH_MAPPING_REQUIREMENT
