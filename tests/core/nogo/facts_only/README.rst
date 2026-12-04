nogo facts-only dependencies
============================

The fixture checks that packages outside ``nogo`` includes still produce facts
for checked dependents, without leaking diagnostics of their own. It covers
both a direct function fact and a method fact on a type re-exported through an
intermediate dependency; the latter must survive two facts-only compilations.
It also checks that a ``no-nogo`` relay can consume an analyzed dependency's
type export without trying to decode the dependency's analyzer facts.
The checked consumer calls a marked relay function: this must not report a fact
that would have been produced if analyzers had run on the relay.

The marked dependency uses an import map, so both lookups must use its
canonical package path rather than its source import path. The direct caller
also declares an unused dependency with the same canonical path and an alias
for the source import. Its facts must not replace the primary dependency's.

The binary fixture confirms that main packages keep their source import
paths in analysis, even though they link as ``main``.

A custom archive rule inside the configured scope exports types for its
checked consumer without running analyzers or producing facts.
The type-export tool follows the custom rule's execution platform, even
when a different worker would otherwise be preferred.
