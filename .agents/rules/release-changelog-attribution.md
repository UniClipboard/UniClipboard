# Release Changelog Attribution

For each generated product changelog, use the selected product's comparison baseline and classify source commits by the code compiled into that product. Android and iOS include shared Go Engine changes through `bindings/mobile`. Exclude paths owned only by another product.

Trace every feature claim and PR citation to a source commit in that product's comparison. Reject placeholders, unsupported claims and unresolved commit references in both English and Simplified Chinese. Verify citation parsing for ASCII and full-width Chinese punctuation.

The current preparation flow and source attribution are described in [Product builds and CLI releases](../../docs/contracts/release-contract.md#prepare-release-and-automatic-merge-dispatch).
