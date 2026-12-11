# 0059. Shared offline Relay uploads

- 状态：已归档（2026-12-11）
- 落地：[Pipeline architecture](../../architecture/pipeline.md)、[Hybrid Relay contract](../../contracts/hybrid-relay-contract.md#shared-uploads-for-offline-recipients)

A single clipboard dispatch can create several copies of the same payload
at the same Relay when several paired devices are offline. The sender pays
the upload and the official allowance cost for each copy. Device-specific
encryption also prevents Relay from discovering this duplication on its
own.

Use one encrypted upload per eligible content view and Relay origin.
Give each recipient an individually wrapped key and a separate mailbox
entry. Charge the official sender allowance for the stored ciphertext
once. Retain separate receiver authorization, download, and acknowledgment.
Scope this to one dispatch to preserve per-device policy, delivery order,
and expiry. Negotiate the new format so existing clients continue to use
their current protocol.
