# 0055 · Large-file sync

- 状态：已采纳
- The cross-network policy in [0057](0057-tiered-transfer-and-lan-direct.md)
  supersedes the per-file transfer setting in this decision.

## Context

The former 2 GiB per-file wire limit prevented larger file sends even when
the clip's total and the receiving device's storage allowed the transfer.
An explicit setting lets users remove the extra per-file restriction.

## Decision

Use zero to remove the per-file setting while retaining the 1 GiB default,
the configured total, the protocol total of 4 GiB, and the storage ledger.
The built-in peer transport negotiates `large_files` before sending bodies
that legacy peers cannot read. The cap fits the existing 64-bit sizes and
streaming body format, so it needs no new framing or wire version.
Keep Relay and temporary transfer limits independent.
