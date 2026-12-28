# Scalar source mapping reference

`reference.json` records requests and responses from the GitHub Actions runner's
next YAML/template parser. Each response records the runner commit in `runnerSha`.
The repository's [mise.toml](../../../../../../../mise.toml) pins the Runny version.
Only elapsed time (`ns`) and allocation counts (`alloc`) are omitted.

The ordinary `TestScalarSourceReferenceRecorded` test compares decoded scalar
values and YAML start positions with these results and requires a source mapping.
The reference reports scalar positions. Separate raw-YAML tests verify token
locations and exclusive end positions. Unknown expression names intentionally
produce reference template errors alongside the parsed YAML result.

With the .NET 8 SDK installed, run `mise install runny` and then
`mise run scalar-source-reference`. The task checks the Runny version before
running the tests. Ordinary Go tests skip live comparisons when `runny` is
missing from `PATH`.

The live test checks the complete Runny reports, including runner commit, decoded
values, source positions and template errors. It validates the recorded request IDs
and protocol version separately because Runny omits them from one-shot reports.
The comparison excludes only timing and allocation measurements.
