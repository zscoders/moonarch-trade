# Delegated SOL execution

The adapter uses the deployed Squads Smart Account Program, the System Program and the SPL Token programs. The owner signs the setup batch. SOL for purchases is wrapped into a separate token account owned by that Phantom address. Squads receives an allowance on that account only. SELL unwraps proceeds to the original address in the same transaction. A sale leaves the remaining cumulative BUY allowance unchanged. A nonce account pays transaction fees from a user-funded reserve and gives the Phantom address withdrawal authority. Creating position accounts also requires a separate rent balance.

The adapter currently provides instruction builders and an offline bank replay. The existing production Phantom and keeper controls still use their original USDC paths. The SOL adapter has no production signer or broadcast entry point.

## Reproduce the wallet tests

Use Python 3.12 and an empty virtual environment. The download step reads public finalized accounts. It verifies the SHA-256 digest of each program and loads the bytecode into a local LiteSVM bank. The replay creates temporary local keys and synthetic balances.

```sh
python3.12 -m venv /tmp/moonarch-sol-test
/tmp/moonarch-sol-test/bin/pip install solders==0.27.1
/tmp/moonarch-sol-test/bin/python moonarch-backend/programs/squads/replay_sol.py --fetch /tmp/moonarch-sol-programs
```

The Orca fixture uses a WSOL/USDC pool. USDC plays the role of a purchased token in that test. The PumpSwap fixture uses a WSOL/Token-2022 memecoin pool. Each test starts with native SOL alone. It checks a BUY, a full SELL into native SOL, an unfillable quote with fee charged, revocation, recovery of an open position without the VPS signature, and withdrawal of the remaining network fee reserve. The cost printed for the round trip includes the two swap transaction fees. Setup transactions, account rent and the separate failed-swap test are excluded.

## AR signals on the VPS

The local `moonarch-api sol-signal` command accepts a JSON request on stdin. It reads the existing Moonarch PostgreSQL screens using `DATABASE_URL` and requests live quotes using `JUPITER_API_KEY`. A zero position quantity requests an entry. The cost and network fees are measured in lamports. For exits, the caller provides the last reconciled fill, position quantity, peak and last pending exit reason. An empty side means that there is no executable order. A stored exit reason survives an unavailable quote. The command computes a decision and cannot move funds.

## Program verification

Squads mainnet program `SMRTzfY6DfH5ik3TKiyLFfXexV8uSG3d2UksSCYdunG` is upgradeable. At finalized slot 479418004 its upgrade authority was `HT3JknwuufXdtVJggz5Z9JcnYtanPpLzTCqLWsVX1Vu2`. Checking bytecode in Moonarch can stop its worker after a change. An outstanding delegation or a position in the program still depends on the on-chain program. The publicly posted Anchor IDL is older than the deployed policy interface. The replay exercises the deployed binary. [Squads mainnet interface notes](https://github.com/Squads-Protocol/smart-account-program/blob/c1e23c50d6b43461a5c85dfed83ad665c4e7bed8/sdk/smart-account-core/test/fixtures/mainnet/IDL-DIFF.md)
