Go action path mapping
======================

``TestSdkArgIsPathMapped`` checks path mapping for SDK arguments.

``TestNogoCgoSourcePositions`` checks the cgo analysis opt-out and verifies
that an analyzer can open the original files from relocated source positions,
including files with the same basename.

``TestNogoPathMapping`` checks paths embedded in exports and mapped action
arguments when analysis imports ordinary or cgo-generated Go types.
