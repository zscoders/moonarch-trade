# ADR 0002 · Replayable market ingestion

Accepted for Phase 1 on 2026-12-06.

## Context

Phase 0 kept one provider snapshot and two isolated operator sessions. Phase 1 needs an archive of public market observations, recovery after disconnects and deterministic replay while ingestion continues. The existing Go API/worker process, PostgreSQL and terminal can support the first implementation.

## Decisions

Use four independent, bounded workers for the Solana address feed, reference pool, pool discovery and Jupiter quotes. One operator switching workspaces or several browsers reading them consumes the same stored observations. Provider calls run outside database transactions. Each lane has a request timeout, bounded responses, a fixed work limit and backoff on failure.

Commit the events, inserted count, provider state, checkpoint and reference-pool projection in one PostgreSQL transaction. Compare the checkpoint revision before applying the batch and enforce unique provider event keys. A short transaction-level advisory lock serializes journal writers. This ensures a reader’s visible sequence watermark cannot pass a lower sequence that is still uncommitted.

Subscribe to finalized Solana logs as wakeups. Read finalized address history over HTTP to obtain transaction identities and block times. On first start, capture the newest page. On subsequent reads, walk backwards to the saved head. Persist the target and pagination boundary after each page. Promote the head only after observing overlap. A missing history boundary produces an explicit gap and leaves the checkpoint available for retry. Market snapshot and quote providers only offer forward observations in this implementation.

Replay follows committed ingestion order. A backfilled transaction may have an older block time than a previously recorded event. Consumers can reconstruct what the terminal had observed at a given watermark and use the event’s own timestamps for chain-time analysis.

## Operational consequences

Migration 002 preserves the available Phase 0 snapshot and both session identities. The archive grows with monitored activity. The local implementation keeps recorded history in the existing PostgreSQL volume. Capacity planning and retention need measured traffic and an explicit archival policy before prolonged deployment. The [provider contracts](../03-integrations.md#phase-1-market-ingestion) define coverage and identity. The [data API](../08-data-api.md#market-replay) owns pagination.
