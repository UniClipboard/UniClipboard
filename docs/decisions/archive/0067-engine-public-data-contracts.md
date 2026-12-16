# 0067 · Engine public data contracts

- 状态：已归档（2026-12-14）
- 落地：[Engine ownership](../../architecture/overview.md#engine-state-ownership), [Engine contract](../../contracts/engine-contract.md#public-data-contracts)

Keeping identical backend and transfer data declarations in the SDK and
services lets a new field compile without reaching callers. A contract
package below both layers gives these values one definition without an
import cycle. The SDK keeps aliases for source compatibility. The cost is
a change in the defining package reported by reflection. This revises the
type identity constraint in 0066 only for the approved set.

Keep construction and methods in `engine`. Moving construction to a separate
runtime would change host integration. Do not expose internal package
aliases. A distinct protocol, error representation or lifetime still
requires a boundary. Sharing the representation of transfer bytes does
not transfer their ownership.
