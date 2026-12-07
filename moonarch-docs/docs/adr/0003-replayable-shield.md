# 0003 · Point-in-time token screening

The P0 implementation starts at each Phase 1 discovery record. A bounded reader refreshes the exact DEX pair, gathers finalized Solana account data, and requests size-matched Jupiter quotes and token flow. It archives inputs before exposing a verdict. Paper and Shadow read the same immutable screening observations. Engine permissions remain session-scoped.

Use deterministic, versioned rules. Preserve missing data, explicit risks, per-provider timestamps, cluster coverage and the original discovery sequence. Support PumpSwap withdrawal accounting first because it is represented in the local discovery archive. Additional pool layouts require their own decoder and withdrawal checks. Display every blocking gate in the terminal and exercise replay, provider failures and both workspace modes before release.

## Archive and recovery

Migration 003 adds an index for Phase 1 discovery records and a separate screening archive. Each new row links its discovery sequence, predecessor, rule version, evaluation time, normalized provider evidence and report. The first captured enrichment belongs to its actual observation time. Earlier discovery timestamps never inherit later mint, holder or quote evidence. New builds must change the rule version when gate semantics change.

One worker selects an unseen discovery or the oldest eligible observation. A pool becomes eligible again after five minutes. Each capture has a 28-second deadline and yields the worker for at least five seconds. New observations across competing readers share a unique predecessor key. A short database lock orders snapshot commits. Phase 1 ingestion and operator reads run independently.

The holder reader first requests finalized mint-filtered program accounts, with a 129-byte token-account slice, at most 4,096 returned rows and a 2 MiB response cap. A partial fallback resolves up to 20 largest accounts to owners. When that also fails, a verified PumpSwap pool can supply a smaller creator-account and vault sample. The evidence retains errors, completeness and the respective account slots. Holder scans may be later than the mint read. A mismatch with observed mint supply blocks a complete-coverage verdict. Cross-wallet beneficial ownership and shared funders are outside the observed control graph. [Solana program accounts](https://solana.com/docs/rpc/http/getprogramaccounts) · [Largest token accounts](https://solana.com/docs/rpc/http/gettokenlargestaccounts)

A pinned snapshot can be read after restart. The API recomputes a current-version report from its original inputs and evaluation time without a provider request. Older versions retain their recorded reports and an explicit archived-rule status. Operators can roll back the application images while preserving migration 003 and all historical evidence. The migration's down step removes the screening archive and its index. Back it up before an intentional schema rollback.
