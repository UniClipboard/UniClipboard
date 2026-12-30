# Mobile private LAN inbox

Run `go run ./tools/formalcheck all private-inbox`. The model follows one
completed root, up to two persisted references, two holders, one interrupted
cleanup and one restart. A native save begins with a live holder. Android opens its input before
releasing the lease, so it can finish reading after unlink. iOS can keep the
lease until the picker completes. Restart drops open handles.

| Property | Implementation and regression |
| --- | --- |
| KeepPublication | Inventory before admission in `privateinbox.Open`. A new root enters the collector through `Hold`. |
| KeepRows | Committed deletions and expiry recheck stored references. `TestPrivateInboxHolders` deletes two records separately. |
| KeepHolder | Content objects pin imports and retained history through the last reader. `TestPrivateInboxHolders` reads after deletion. |
| Reclaimed | Final release, maintenance and startup retry cleanup. `TestPrivateInboxCleanup` covers eviction and restart. |
| SavedAfterCleanup | The probe reaches a surviving saved copy. `TestPrivateInboxSave` and `settings-media` check file identity and lifetime. |

Recovery assumes eventual filesystem and database access and a fair cleanup
opportunity. The model abstracts path validation, OS file identity, native I/O,
transfer authorization and native picker behavior. It makes no device claims.
The early, shared, busy and stuck mutations independently break these guards
or retry progress.
