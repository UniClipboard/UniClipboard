# CI Artifact Provenance

When a CI job reuses a receipt or build artifact, bind it to the execution that produced it. A copied successful job may carry its prior receipt only when the job name and execution start and finish match, and the execution finished before the copied row was created. A fresh execution requires a fresh receipt.

Store compiled test binaries under package-specific paths. Record a checksum for each output so packages with the same basename cannot overwrite one another unnoticed.

For release retries, reuse the successful build's exact artifact and checksum manifest from the same run. Verify source, artifact identity and bytes before upload. Replay rejection with a well-formed but incorrect digest, not only a missing digest. If a prior upload has an uncertain outcome, reconcile that attempt before sending again.
