# 0006 · Wallet identity and execution rehearsal

Phase 5 builds on the existing Paper ledger and Shadow workspace. Phantom proves ownership through a single-use, origin-bound Ed25519 login challenge. The HTTP application can request an unsigned Jupiter mainnet order for a separate watch-only address. Paper and Shadow have no transaction signing capability.

The local execution command owns its dedicated development key. It accepts a provisioned, time-limited approval and local Jupiter-compatible and RPC endpoints. Its first route profile accepts a single legacy SPL Token Swap leg through Jupiter v6, pre-existing token accounts, and a reviewed account list. Validate the wire message before signing, persist the signature before submission, then reconcile finalized RPC token and fee deltas exactly once. A lost submit response leads to signature lookup. Independent signer review and a live canary remain separate release gates.

## Signer review record

The implementation review traced the command from the approved intent through decoding, lookup-table resolution, simulation, spending limits, signing, request binding and finalized settlement. The executable accepts only literal loopback providers and the approval must match a private local genesis. Wallet login and Shadow have no path to the signing command. The negative and recovery cases are recorded in [Phase 5 acceptance](../../VALIDATION.md#phase-5-implementation--2026-12-06). This review was performed during implementation. Independent review of the signer, actual deployed program versions, authority and pool accounts is outstanding.

Migrations 008–009 add wallet proof/session storage, watch-only previews, durable local approvals, execution records and unique receipts. To roll back the application, stop the local execution command, preserve its database and restore the previous application images. Resolve UNKNOWN and MISMATCH records before retiring that ledger. The SQL Down migrations remove history and require a backup.
