---
tag: testing
author: jay-flowers
category: pattern
created_at: 2026-12-29T23:14:51Z
identity: testing-20261229T231451-jay-flowers
tier: draft
as_of: "gh-hud@dc9af36f4c67a6111005dc5db2c6a92affbe3d35"
---

Testing a select that handles multiple channel closures deterministically: when a real shutdown closes both channels and select picks randomly (causing flaky Gaze coverage 15.7->16.8), split into one-closed-channel-per-subtest — each subtest closes only snaps or only events, leaving the other open, so the closed-channel case is the only ready select branch and both exits are covered every run without flakiness. Verified by asserting Receive false and Err nil (no zero-value sent).
