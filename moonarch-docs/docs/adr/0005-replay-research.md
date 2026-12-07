# 0005 · Local AR-S2 research

Freeze the replay and security watermarks, retain rejected discoveries, then collect timestamped exact-quantity exit probes in a separate quote-only worker. Fit local models in an isolated research process. Compare the frozen AR-S1 policy and the AR-S2 candidate on the same chronological windows with identical execution costs, a purge, an embargo and a final holdout. Publish a versioned research read model for Paper and Live Market. Only the existing AR-S1 engine can create paper intents. Model promotion requires a separate operator decision.

The initial archive contains blocked tokens and one-USDC round trips, with different token quantities across samples. Preserve that selection history. Missing observations and unobserved outcomes have explicit coverage states. Production metrics use archived market evidence. Controlled fixtures exercise both branches of the research workflow in tests.

## Operations

Migrations 005–007 add exact-quantity observations unique by screen and tick, frozen research runs, per-run predictions and an observation-time index. The observer and trainer run as separate local processes. Stopping these services pauses research and preserves the saved evidence. Roll back with the previous application image and retain the database. A migration downgrade removes research history and requires a backup. The Phase 3 ledger and fixture remain independently reproducible. [Training and reproduction commands](../../../moonarch-backend/README.md#local-ar-s2-research)
