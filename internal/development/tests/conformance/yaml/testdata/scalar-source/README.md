# Scalar source mapping reference

`reference.json` records 18 requests and responses from the original runner's
next YAML/template parser at runner commit
`2c08e0f25a4a47d58d3b7a04f70bb13cd84861e6`.
Only elapsed time (`ns`) and allocation counts (`alloc`) are omitted.

The ordinary `TestScalarSourceReferenceRecorded` test compares decoded scalar
values and YAML start positions with these results and requires a source mapping.
The reference reports scalar positions. Separate raw-YAML tests verify token
locations and exclusive end positions. Unknown expression names intentionally
produce reference template errors alongside the parsed YAML result.

With the .NET 8 SDK installed, run `mise install runny` and then
`mise run scalar-source-reference`. The task sets `ACTIONLINT_RUNNY=runny`
to use the version pinned in `mise.toml`. Leave the variable unset to skip
live comparisons during ordinary Go tests.

The live test checks the complete Runny reports, including runner commit, decoded
values, source positions and template errors. It validates the recorded request IDs
and protocol version separately because Runny omits them from one-shot reports.
The comparison excludes only timing and allocation measurements.
