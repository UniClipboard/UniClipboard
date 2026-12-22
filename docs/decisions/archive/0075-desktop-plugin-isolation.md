# 0075 · Isolate plugins when Desktop releases ownership

- 状态：已归档（2026-12-22）
- 落地：[Headless service](../../architecture/headless.md#plugin-lifetime-on-desktop-release), [Pipeline](../../architecture/pipeline.md), [Plugin lifecycle](../../contracts/plugin-contract.md#2-生命周期与失败), [Plugin status](../../contracts/local-service-plugins-contract.md)

The service obtains a private retirement function during Engine construction.
It selects running pins under the activation and installation locks. The Engine
detaches their capabilities before waiting for cleanup. A timeout leaves the
instances isolated. The public Engine API and the owner pipe remain unchanged.

## Reproduction and constraints

Start a Desktop-owned service at 2.7.0 with an enabled Lua processor requiring
Desktop 2.7.0. Send the exact release marker and EOF on the owner pipe.
The service reports standalone mode and no Desktop version. The plugin list
reports both incompatibility and a running version. This demonstrates stale
membership. A callback counter is needed to prove execution after release.

Preserve the [ownership contract](../../contracts/local-service-contract.md).
Keep the PID, service generation, Engine, directory, history and CLI leases.
Preserve the configured plugin, installed pin, data and sync settings. Keep
unrelated plugins running. Rejecting release or restarting the Engine would
break the ownership contract. A management check alone leaves processor,
observer and backend dispatch paths reachable.

## Proposed internal design

Treat loss of Desktop as permanent for this service generation. Associate
each admitted external instance with the effective requirements of its running
pin, including aliases and distribution overrides. Use one host-owned lifetime
for the Desktop-dependent group. Keep the version decision outside Engine.
Before implementation, establish how to bind that lifetime to every capability
without expanding the public SDK. Today the public stop operation supports
only a subset of Go processes. Lua chains are assembled at startup. This is
an unresolved integration constraint.

1. Serialize release with activation, replacement, rollback and hot reload.
   Read the release marker outside locks. Close admission for the affected
   group before publishing standalone mode. Revalidate any prepared install
   when committing it. Avoid holding the lifecycle mutex across callbacks.
2. Retire affected registrations as a group. Stop dispatch of processors,
   observers, actions, enrichers, management calls, backend sends and retries.
   Reject queued calls at entry. Drain or cancel in-flight work using existing
   callback deadlines. Do not acknowledge a successful drain on timeout.
   Keep late completions fenced from publication.
3. Publish the remaining registry and runtime backend policies together.
   Close affected processes and Lua states once. Remove stale reload handles.
   Expose the incompatible reason with no running version. Repeat release
   safely. Allow reactivation only on a compatible future generation.

## Acceptance before adoption

Exercise exact marker, duplicate release, malformed input and owner death.
Race a blocked callback, an update, a queued observer and a backend retry
against release. Measure callback and process counts after the transition.
Require zero new calls, no duplicate closes, no change to persisted settings
and continued operation of a control plugin and CLI lease. Verify identity
and history across handoff, then compatible recovery after a clean restart.
Resolve the internal lifetime binding and timeout behavior before adoption.
