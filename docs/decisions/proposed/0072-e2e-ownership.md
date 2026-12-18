# 0072 · E2E ownership and sample-first consolidation

- Status — Accepted, pending sample acceptance and consolidation.
- Landing page — [E2E responsibilities](../../architecture/e2e.md).

## Context

A mobile pairing change can affect Windows integration, transfer feedback and
conflict handling because those suites import a complete controller. Desktop
selection and CI parse the same case metadata independently. Moving directories
alone would preserve both dependencies.

## Choice

Use Runner, Scenario, Driver and Lab as responsibility boundaries. Keep one
business verdict per behavior, independent of the device binding. Share the
evidence requirements across suites. Preserve native selectors and specialized
operations. Require a working sample in each execution family before scaling out.

A single replacement runtime would duplicate working testscript, UI and
multi-host capabilities during conversion. Leaving each controller independent
would keep ownership ambiguous. Introduce shared code only for demonstrated
consumers. Compare old and new endpoints, failure behavior and cleanup before
retiring any path.
