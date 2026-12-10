"""Run the SOL round trip locally using finalized Solana program bytes and a pinned pool."""
import argparse
import base64
import hashlib
import json
import zlib
import os
import urllib.request
from pathlib import Path

from solders.account import Account
from solders.clock import Clock
from solders.compute_budget import set_compute_unit_limit
from solders.keypair import Keypair
from solders.litesvm import LiteSVM
from solders.message import MessageV0, to_bytes_versioned
from solders.null_signer import NullSigner
from solders.system_program import withdraw_nonce_account, WithdrawNonceAccountParams
from solders.transaction import VersionedTransaction
from solders.transaction_metadata import FailedTransactionMetadata

import sol_trading as trading
from sol_trading import Pubkey, TOKEN, WSOL, SQUADS, WHIRLPOOL

PROGRAMS = {
    SQUADS: ("2g3u9qgz4adKQVN1TUoh7bbBKqaSsjXtz1yX2ptagW5T", "1c95bd7be140589d2aec38a85d7ecfe70ec69639277f622c898f821ab1d636fa"),
    WHIRLPOOL: ("CtXfPzz36dH5Ws4UYKZvrQ1Xqzn42ecDW6y8NKuiN8nD", "c422b22f3eefe86dd55878a4f505b9c68c26e241dc96af1573ca032b24b8ee3f"),
    trading.PUMPSWAP: ("6naEzKeUuFh1Jeeu51NXQgr5qkXgXtc9WKNct4xynVJc", "f805e0e4f4af4113e4b131b845de63d4c3562c0c7dc26a7d92b1717253e2f47e"),
    trading.TOKEN_2022: ("DoU57AYuPFu2QU514RktNPG22QhApEjnKxnBcu4BHDTY", "15a2e615a42e20f31714bbaaee43002ae6f1cda2e8d7118243117ab3c1342e2d"),
    TOKEN: ("3gvYRKWyXRR9xKWe1ZjPhLY5ZJRN7KDB4rFZFGoJfFk2", "8190d3f7ceb6cb7a7a8d8924bff89f9f611e15ce1f806f2b6237f3311a98f697"),
}
MINT = Pubkey.from_string("EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v")
POOL = Pubkey.from_string("83v8iPyZihDEjDdY8RdZddyZNyUtXngz69Lgo9Kt5d6d")


def fetch_programs(directory):
    """Download executable bytes via read-only finalized RPC, never loading a key."""
    directory.mkdir(parents=True, exist_ok=True)
    rpc = os.environ.get("MOONARCH_SOLANA_RPC_URL", "https://api.mainnet-beta.solana.com")
    for program, (program_data, digest) in PROGRAMS.items():
        path = directory / (str(program) + ".so")
        if path.is_file() and hashlib.sha256(path.read_bytes()).hexdigest() == digest:
            continue
        request = {"jsonrpc": "2.0", "id": 1, "method": "getAccountInfo", "params":
                   [program_data, {"commitment": "finalized", "encoding": "base64"}]}
        req = urllib.request.Request(rpc, data=json.dumps(request).encode(), headers={"Content-Type": "application/json"})
        with urllib.request.urlopen(req, timeout=60) as response:
            info = json.load(response)["result"]["value"]
        raw = base64.b64decode(info["data"][0], validate=True)
        if info["owner"] != "BPFLoaderUpgradeab1e11111111111111111111111" or raw[:4] != bytes([3, 0, 0, 0]):
            raise ValueError(f"Unexpected program-data account for {program}")
        code = raw[45:]
        if hashlib.sha256(code).hexdigest() != digest:
            raise ValueError(f"Program {program} changed since the fixture; review the new build")
        path.write_bytes(code)


def run(program_dir, pumpswap=False):
    fixture = json.loads(Path(__file__).with_name("whirlpool_fixture.json").read_text())
    config = fixture["config"]
    if pumpswap:
        fixture = json.loads(Path(__file__).with_name("pumpswap_fixture.json").read_text())
        accounts = [Pubkey.from_string(k) for k in fixture["tradeAccounts"]]
        mint, token_program = accounts[3], accounts[9]
    else:
        mint, token_program = MINT, TOKEN
    bank = LiteSVM()
    for program, (_, digest) in PROGRAMS.items():
        raw = (program_dir / (str(program) + ".so")).read_bytes()
        if hashlib.sha256(raw).hexdigest() != digest:
            raise ValueError(f"Unexpected finalized program bytes for {program}")
        bank.add_program(program, raw)
    for key, account in fixture["accounts"].items():
        data = zlib.decompress(base64.b64decode(account["data"]))
        bank.set_account(Pubkey.from_string(key), Account(account["lamports"], data, Pubkey.from_string(account["owner"])))
    bank.set_account(Pubkey.from_string(config["address"]), Account(int(config["lamports"]), base64.b64decode(config["dataBase64"]), SQUADS))
    bank.set_clock(Clock(fixture["slot"], fixture["unix"] - 86400, 1110, 1111, fixture["unix"]))
    owner, session = Keypair(), Keypair()
    user, payer = owner.pubkey(), session.pubkey()
    bank.airdrop(user, 1_000_000_000)
    settings = trading.settings_address(int(config["decoded"]["smartAccountIndex"]) + 1)
    position = trading.position_address(settings)

    def sign(signer, instructions, extra=()):
        message = MessageV0.try_compile(signer.pubkey(), [set_compute_unit_limit(1_000_000), *instructions], [], bank.latest_blockhash())
        tx = VersionedTransaction(message, [signer, *extra])
        assert len(bytes(tx)) <= 1232, len(bytes(tx))
        return tx

    def submit(tx, should_fail=False):
        result = bank.send_transaction(tx)
        if isinstance(result, FailedTransactionMetadata) and not should_fail:
            raise AssertionError(f"{result.err()} {result.meta().logs()[-8:]}")
        if not isinstance(result, FailedTransactionMetadata) and should_fail:
            raise AssertionError("Expected the local bank to reject the transaction")
        return result

    def send(signer, instructions, extra=(), should_fail=False):
        return submit(sign(signer, instructions, extra), should_fail)

    def balance(who, mint):
        address = trading.capital_address(user, settings) if who == user and mint == WSOL else trading.ata(who, mint, TOKEN if mint == WSOL else token_program)
        account = bank.get_account(address)
        return int.from_bytes(account.data[64:72], "little") if account else 0

    amount, cap = 5_000_000, 15_000_000
    rent = bank.minimum_balance_for_rent_exemption(165)
    source = trading.capital_address(user, settings)
    plan = trading.enrollment(user, payer, int(config["decoded"]["smartAccountIndex"]) + 1,
        Pubkey.from_string(config["decoded"]["treasury"]), cap, amount, 100_000, rent,
        bank.minimum_balance_for_rent_exemption(80), 5*rent + bank.minimum_balance_for_rent_exemption(0))
    # All owner signatures are collected before any submission, as in a
    # signAllTransactions batch. Only the fee account creation needs a co-sign.
    signed = [sign(owner, instructions) for instructions in plan[:-1]]
    funding = sign(owner, plan[-1], [NullSigner(payer)])
    before_settings = bank.get_balance(user)
    for tx in signed:
        submit(tx)
    setup_cost = before_settings - bank.get_balance(user)
    assert all(bank.get_account(trading.policy_address(settings, seed)).owner == SQUADS
               for seed in range(1, trading.ACCOUNT_POLICY+1))
    assert list(funding.message.account_keys[:2]) == [user, payer]
    co_signed = VersionedTransaction.populate(funding.message,
        [funding.signatures[0], session.sign_message(to_bytes_versioned(funding.message))])
    submit(co_signed)
    buy_seed = trading.PUMP22_BUY if pumpswap else trading.ORCA_BUY_A
    sell_seed = trading.PUMP22_SELL if pumpswap else trading.ORCA_SELL_B
    ata_seed = trading.ACCOUNT_POLICY
    assert balance(user, WSOL) == cap and balance(position, WSOL) == 0

    execute = lambda seed, rule, inner: trading.policy_execute(settings, payer, seed, rule, inner)
    def swap(buy, quantity, minimum):
        if pumpswap:
            return trading.pumpswap_instruction(user, settings, accounts, buy, quantity, minimum)
        pool = bank.get_account(POOL).data
        vaults = [Pubkey.from_bytes(pool[start:start+32]) for start in [133, 213]]
        # This trade fits within the current tick array in both directions.
        tick = Pubkey.from_string("BNkEhhngq4oHRMf6sWzdcyacNW3TSLCnEJ2gWpjedTaK")
        oracle = Pubkey.find_program_address([b"oracle", bytes(POOL)], WHIRLPOOL)[0]
        return trading.whirlpool_swap(user, settings, POOL, *vaults, [tick]*3, oracle, mint, buy, buy, quantity, minimum)
    minimum_buy = 800_000_000 if pumpswap else 296_000
    minimum_sell = 4_600_000 if pumpswap else 4_900_000
    seeds = list(range(1, trading.ACCOUNT_POLICY + 1))
    start_fee = bank.get_balance(payer)
    send(session, [execute(ata_seed, 2 if pumpswap else 1, trading.create_position_ata(settings, mint, token_program)),
                   execute(buy_seed, 0, swap(True, amount, minimum_buy))])
    acquired = balance(position, mint)
    assert acquired >= minimum_buy and balance(user, WSOL) == cap - amount
    before_sell = bank.get_balance(user)
    send(session, [execute(ata_seed, 1, trading.create_position_ata(settings, WSOL)),
                   execute(sell_seed, 0, swap(False, acquired, minimum_sell)),
                   execute(ata_seed, 0, trading.settle_sol(user, settings))])
    received = bank.get_balance(user) - before_sell
    assert received >= minimum_sell and balance(position, mint) == 0 and balance(position, WSOL) == 0
    successful_fees = start_fee - bank.get_balance(payer)
    assert successful_fees > 0

    # A normal swap with an unfillable minimum must roll back while charging only this user's reserve.
    before_failure = bank.get_balance(payer)
    send(session, [execute(buy_seed, 0, swap(True, amount, minimum_buy * 100))], should_fail=True)
    failed_fee = before_failure - bank.get_balance(payer)
    assert failed_fee > 0 and balance(user, WSOL) == cap - amount and balance(position, mint) == 0
    send(session, [execute(buy_seed, 0, swap(True, amount, minimum_buy + 1))])
    open_position = balance(position, mint)
    assert open_position > 0 and balance(user, WSOL) == cap-2*amount
    send(owner, [trading.revoke_wrapped_sol(user, settings),
                 *[trading.remove_policies(user, settings, seeds[i:i+3]) for i in range(0, len(seeds), 3)]])
    send(owner, trading.return_position(user, settings, mint, open_position, 6, token_program))
    assert balance(user, mint) == open_position and balance(position, mint) == 0
    bank.expire_blockhash()
    reclaim = bank.get_balance(payer)
    send(owner, [withdraw_nonce_account(WithdrawNonceAccountParams(nonce_pubkey=payer,
                 authorized_pubkey=user, to_pubkey=user, lamports=reclaim))])
    assert (bank.get_balance(payer) or 0) == 0 and int.from_bytes(bank.get_account(source).data[72:76], "little") == 0
    unspent = bank.get_balance(source)
    before_unwrap = bank.get_balance(user)
    send(owner, [trading.unwrap_unused_capital(user, settings)])
    assert bank.get_account(source) is None
    assert bank.get_balance(user) - before_unwrap == unspent - 5_000
    assert all(bank.get_account(trading.policy_address(settings, seed)) is None for seed in seeds)
    print(json.dumps(dict(dex="pumpswap" if pumpswap else "orca", setupTransactions=len(plan), settingsAndPoliciesLamports=setup_cost, fixtureSlot=fixture["slot"], buyLamports=amount, receivedTokenAtoms=acquired,
          sellLamportsToOwner=received, successfulFeeLamports=successful_fees,
          roundTripNetLamports=received-amount-successful_fees, failedFeeLamports=failed_fee,
          recoveredFeeReserveLamports=reclaim, recoveredPositionAtoms=open_position, unspentCapitalLamports=cap-2*amount), indent=2))


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("program_dir", type=Path)
    parser.add_argument("--fetch", action="store_true", help="download pinned program bytes from finalized RPC")
    args = parser.parse_args()
    folder = args.program_dir
    if args.fetch:
        fetch_programs(folder)
    run(folder)
    run(folder, pumpswap=True)
