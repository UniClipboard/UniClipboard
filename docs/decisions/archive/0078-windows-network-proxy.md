# 0078 · Download proxy for the plugin marketplace and Desktop updater

- 状态：已归档（2026-12-26）
- 落地：[Download proxy](../../contracts/local-service-config-contract.md#download-proxy), [Plugin marketplace](../../architecture/desktop-runtime.md#online-plugin-marketplace), [Native updates](../../architecture/releases.md#native-application-updates), [Headless service](../../architecture/headless.md).

The peer connectivity request in [#1047](https://github.com/UniClipboard/UniClipboard/issues/1047) remains separate.

## Decision

Use the same download proxy selection for the plugin marketplace and
the built-in Desktop updater. Keep the operating system configuration,
process environment and default HTTP transport unchanged. Keep all sync
and pairing decisions outside this feature.

Use one [profile preference](../../contracts/local-service-config-contract.md#download-proxy)
under Settings → General. Automatic follows Windows system proxy settings.
An explicit HTTP or SOCKS5 URL takes precedence. Clear and save to restore
Automatic. Do not add per-feature settings or application-wide exclusions.

The previous design considered a profile-wide proxy and DERP-only
Tailcat. That required changes to two network forks, disabled
opportunistic peer UDP and changed the behavior of existing pairs.
Neither download path requires those changes. Keep the released module
pins. Leave Tailcat, Tailscale, LAN Direct, Hybrid Relay, object storage,
Cloud accounts, previews, announcements and telemetry unchanged.

## Ownership

| Operation | Owner | Required coverage |
|---|---|---|
| Browse or refresh plugins | [Service](../../../app/service/internal/host/plugin_settings.go) | [Registry requests](../../../app/service/internal/luascripts/marketplace.go), all supported versions, mirror and upstream. Keep offline and cache-only reads local. |
| Install and replace plugins | Service and [standalone CLI](../../../app/service/cmd/unic/plugin.go) | [Ref resolution and source archives](../../../app/service/internal/luascripts/github.go), [release assets](../../../app/service/internal/luascripts/artifact.go), retries and redirects. Preserve pinned commits and host compatibility. |
| Manual and scheduled update checks | [unicd](../../../app/service/cmd/unicd/update.go) | Stable and Alpha feeds, signed metadata and cached selections in desktop and lightweight operation. |
| Download an update | [Desktop and daemon sources](../../../internal/desktopupdate/daemon.go) | [Mirror lookup](../../../internal/desktopupdate/mirrors.go), [Range probes, retries and resume](../../../internal/desktopupdate/download.go), signed patches and full packages. Include full fallback after the daemon exits. |

A mirror selects the content source. A proxy selects how to reach that
source. Changing mirrors or falling back to an official source must preserve
an explicit proxy choice. Never send proxy settings to a remote service or
pass them to downloaded plugin processes. External browsers, package managers
and independent toolchain downloads during a source build remain separate.

## Failure and verification

Preserve existing request deadlines, cancellation, URL and redirect checks,
signature and size checks, activation rules, restart consent and rollback.
Keep the previous installed version on failure. The catalog may show validated
cache or bundled entries with its existing warning. No credentials, network
addresses or raw proxy errors belong in diagnostics.

Verify on a private forwarding proxy with the origin independently reachable.
Require positive evidence for each network phase. Refuse requests at the proxy
and require zero origin requests on that attempt. Verify both the service and
Desktop download owners. Verify the original unconfigured behavior separately.
