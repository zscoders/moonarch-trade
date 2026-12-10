"""Squads mainnet instructions for owner-controlled, capped wrapped-SOL swaps.

The owner controls settings. The VPS key can execute only the installed swap,
settlement and account-creation policies. No RPC, private keys or broadcast here.
Wire layouts follow Squads execute_settings_transaction_sync / execute_transaction_sync_v2.
"""
import hashlib
from struct import pack

from solders.instruction import AccountMeta, Instruction
from solders.pubkey import Pubkey
from solders.system_program import (create_account_with_seed, CreateAccountWithSeedParams,
    create_nonce_account, transfer, TransferParams)

SQUADS = Pubkey.from_string("SMRTzfY6DfH5ik3TKiyLFfXexV8uSG3d2UksSCYdunG")
WHIRLPOOL = Pubkey.from_string("whirLbMiicVdio4qvUfM5KAg6Ct8VwpYzGff3uctyCc")
TOKEN = Pubkey.from_string("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA")
TOKEN_2022 = Pubkey.from_string("TokenzQdBNbLqP5VEhdkAS6EPFLC1PHnBqCXEpPxuEb")
PUMPSWAP = Pubkey.from_string("pAMMBay6oceH9fJKBRHGP5D4bD4sWpmSwMn52FMfXEA")
ASSOCIATED = Pubkey.from_string("ATokenGPvbdGVxr1b2hvZbsiqW5xWH25efTNsLJA8knL")
WSOL = Pubkey.from_string("So11111111111111111111111111111111111111112")
SYSTEM = Pubkey.default()


def discriminator(name):
    return hashlib.sha256(("global:" + name).encode()).digest()[:8]


def meta(key, writable=False, signer=False):
    return AccountMeta(key, signer, writable)


def vector(items):
    return pack("<I", len(items)) + b"".join(items)


def pda(*seeds):
    return Pubkey.find_program_address([b"smart_account", *seeds], SQUADS)[0]


def settings_address(index):
    return pda(b"settings", index.to_bytes(16, "little"))


def position_address(settings):
    return pda(bytes(settings), b"smart_account", bytes([0]))


def policy_address(settings, seed):
    return pda(b"policy", bytes(settings), pack("<Q", seed))


def ata(owner, mint, token_program=TOKEN):
    return Pubkey.find_program_address([bytes(owner), bytes(token_program), bytes(mint)], ASSOCIATED)[0]


def capital_seed(settings):
    return "moonarch-" + hashlib.sha256(bytes(settings)).hexdigest()[:23]


def capital_address(owner, settings):
    return Pubkey.create_with_seed(owner, capital_seed(settings), TOKEN)


def wrap_capital(owner, settings, limit, rent):
    if min(limit, rent) <= 0:
        raise ValueError("invalid SOL capital or rent")
    account = capital_address(owner, settings)
    create = create_account_with_seed(CreateAccountWithSeedParams(from_pubkey=owner, to_pubkey=account,
        base=owner, seed=capital_seed(settings), lamports=limit+rent, space=165, owner=TOKEN))
    initialize = Instruction(TOKEN, bytes([18])+bytes(owner), [meta(account, True), meta(WSOL)])
    return [create, initialize, approve_wrapped_sol(owner, settings, limit)]


def create_settings(owner, index, treasury):
    """A single expected candidate makes a race for the global index fail atomically."""
    settings = settings_address(index)
    data = (discriminator("create_smart_account") + b"\x00" + pack("<H", 1)
            + vector([bytes(owner) + b"\x07"]) + pack("<I", 0)
            + b"\x01" + bytes(owner) + b"\x00")
    return Instruction(SQUADS, data, [
        meta(pda(b"program_config"), True), meta(treasury, True), meta(owner, True, True),
        meta(SYSTEM), meta(SQUADS), meta(settings, True),
    ])


def key_at(index, address):
    return bytes([index, 0]) + vector([bytes(address)]) + b"\x00"


def equal_bytes(offset, value):
    return pack("<QBI", offset, 5, len(value)) + value + bytes([0])


def owned_token_at(index, owner, token_program=TOKEN):
    # An initialized classic token account with no delegate and no close authority.
    checks = [equal_bytes(32, bytes(owner)), equal_bytes(72, bytes(4)),
              equal_bytes(108, b"\x01"), equal_bytes(129, bytes(4))]
    return bytes([index, 1]) + vector(checks) + b"\x01" + bytes(token_program)


def rule(program, accounts, data):
    return bytes(program) + vector(accounts) + vector(data)


def whirlpool_rule(owner, settings, buy, a_to_b, buy_lamports):
    position = position_address(settings)
    source, destination = (3, 5) if a_to_b else (5, 3)
    accounts = [key_at(0, TOKEN), key_at(1, position)]
    if buy:
        accounts.extend([key_at(source, capital_address(owner, settings)), owned_token_at(destination, position)])
    else:
        accounts.extend([owned_token_at(source, position), key_at(destination, ata(position, WSOL))])
    data = [equal_bytes(0, discriminator("swap")), equal_bytes(40, bytes([1, a_to_b]))]
    if buy:
        data.append(equal_bytes(8, pack("<Q", buy_lamports)))
    return rule(WHIRLPOOL, accounts, data)


def settlement_rule(owner, settings):
    position = position_address(settings)
    # Unwrap all proceeds into native SOL without consuming another account rent.
    return rule(TOKEN, [key_at(0, ata(position, WSOL)), key_at(1, owner), key_at(2, position)],
                [equal_bytes(0, bytes([45, 0]))])


def create_ata_rule(settings, token_program=TOKEN):
    position = position_address(settings)
    return rule(ASSOCIATED, [key_at(0, position), key_at(2, position),
                             key_at(4, SYSTEM), key_at(5, token_program)], [equal_bytes(0, b"\x01")])


def create_policy(owner, settings, session, seed, rules):
    if not rules or owner == session or not session.is_on_curve():
        raise ValueError("invalid policy signer or constraints")
    # PolicyCreate / ProgramInteraction. No hooks, no unrestricted Settings signer.
    policy = (b"\x07" + pack("<Q", seed) + bytes([3, 0]) + vector(rules) + bytes(6)
              + vector([bytes(session) + b"\x07"]) + pack("<HI", 1, 0) + bytes(2))
    data = discriminator("execute_settings_transaction_sync") + b"\x01" + vector([policy]) + b"\x00"
    return Instruction(SQUADS, data, [meta(settings, True), meta(owner, True, True),
                       meta(SYSTEM), meta(SQUADS), meta(owner, signer=True),
                       meta(policy_address(settings, seed), True)])


def policy_execute(settings, session, seed, rule_index, instruction):
    position = position_address(settings)
    accounts = []
    for account in instruction.accounts:
        if account.is_signer and account.pubkey != position:
            raise ValueError("unexpected inner signer")
        accounts.append(meta(account.pubkey, account.is_writable))
    count = len(accounts)
    encoded = (bytes([1, count, count]) + bytes(range(count))
               + pack("<H", len(instruction.data)) + instruction.data)
    data = (discriminator("execute_transaction_sync_v2") + bytes([0, 1, 1, 1, 1])
            + vector([bytes([rule_index])]) + bytes([1, 0]) + pack("<I", len(encoded)) + encoded)
    policy = policy_address(settings, seed)
    return Instruction(SQUADS, data, [meta(policy, True), meta(SQUADS), meta(session, signer=True),
                                      *accounts, meta(instruction.program_id), meta(policy)])


def create_position_ata(settings, mint, token_program=TOKEN):
    position = position_address(settings)
    return Instruction(ASSOCIATED, b"\x01", [meta(position, True, True), meta(ata(position, mint, token_program), True),
                       meta(position), meta(mint), meta(SYSTEM), meta(token_program)])


def settle_sol(owner, settings):
    position = position_address(settings)
    return Instruction(TOKEN, bytes([45, 0]), [meta(ata(position, WSOL), True), meta(owner, True),
                                        meta(position, signer=True)])


def whirlpool_swap(owner, settings, pool, vault_a, vault_b, ticks, oracle, token_mint,
                   buy, a_to_b, amount, minimum):
    if token_mint == WSOL or amount <= 0 or minimum <= 0 or len(ticks) != 3:
        raise ValueError("invalid SOL swap")
    position = position_address(settings)
    source = capital_address(owner, settings) if buy else ata(position, token_mint)
    destination = ata(position, token_mint) if buy else ata(position, WSOL)
    user_a, user_b = (source, destination) if a_to_b else (destination, source)
    sqrt_limit = 4295048016 if a_to_b else 79226673515401279992447579055
    data = (discriminator("swap") + pack("<QQ", amount, minimum)
            + sqrt_limit.to_bytes(16, "little") + bytes([1, a_to_b]))
    return Instruction(WHIRLPOOL, data, [meta(TOKEN), meta(position, signer=True), meta(pool, True),
                       meta(user_a, True), meta(vault_a, True), meta(user_b, True), meta(vault_b, True),
                       *[meta(tick, True) for tick in ticks], meta(oracle)])


def approve_wrapped_sol(owner, settings, limit):
    if limit <= 0:
        raise ValueError("authorization must be positive")
    return Instruction(TOKEN, bytes([13]) + pack("<QB", limit, 9),
                       [meta(capital_address(owner, settings), True), meta(WSOL), meta(position_address(settings)),
                        meta(owner, signer=True)])


def revoke_wrapped_sol(owner, settings):
    return Instruction(TOKEN, bytes([5]), [meta(capital_address(owner, settings), True), meta(owner, signer=True)])


def remove_policies(owner, settings, seeds):
    addresses = [policy_address(settings, seed) for seed in seeds]
    actions = [bytes([9]) + bytes(address) for address in addresses]
    data = discriminator("execute_settings_transaction_sync") + bytes([1]) + vector(actions) + bytes([0])
    return Instruction(SQUADS, data, [meta(settings, True), meta(owner, True, True),
                       meta(SYSTEM), meta(SQUADS), meta(owner, signer=True),
                       *[meta(address, True) for address in addresses]])


def owner_execute(owner, settings, instructions):
    """Owner-only synchronous execution for independent recovery from the position PDA."""
    position = position_address(settings)
    remaining = [meta(owner, signer=True)]
    compiled = []
    for instruction in instructions:
        program_index = len(remaining)
        remaining.append(meta(instruction.program_id))
        indices = []
        for key in instruction.accounts:
            if key.is_signer and key.pubkey != position:
                raise ValueError("unexpected recovery signer")
            indices.append(len(remaining))
            remaining.append(meta(key.pubkey, key.is_writable))
        compiled.append(bytes([program_index, len(indices), *indices])
                        + pack("<H", len(instruction.data)) + instruction.data)
    raw = bytes([len(compiled)]) + b"".join(compiled)
    data = discriminator("execute_transaction_sync") + bytes([0, 1]) + pack("<I", len(raw)) + raw
    return Instruction(SQUADS, data, [meta(settings), meta(SQUADS), *remaining])


def return_position(owner, settings, mint, quantity, decimals, token_program=TOKEN):
    if quantity <= 0:
        raise ValueError("position quantity must be positive")
    position = position_address(settings)
    source, destination = ata(position, mint, token_program), ata(owner, mint, token_program)
    create = Instruction(ASSOCIATED, bytes([1]), [meta(owner, True, True), meta(destination, True),
                         meta(owner), meta(mint), meta(SYSTEM), meta(token_program)])
    move = Instruction(token_program, bytes([12]) + pack("<QB", quantity, decimals),
                       [meta(source, True), meta(mint), meta(destination, True), meta(position, signer=True)])
    close = Instruction(token_program, bytes([9]), [meta(source, True), meta(owner, True), meta(position, signer=True)])
    return [create, owner_execute(owner, settings, [move, close])]


def pumpswap_rule(owner, settings, token_program, buy, buy_lamports):
    if token_program not in (TOKEN, TOKEN_2022):
        raise ValueError("unsupported position token program")
    position = position_address(settings)
    quote_account = capital_address(owner, settings) if buy else ata(position, WSOL)
    accounts = [key_at(1, position), key_at(4, WSOL), owned_token_at(5, position, token_program),
                key_at(6, quote_account), key_at(9, token_program), key_at(10, TOKEN), key_at(11, SYSTEM)]
    data = [equal_bytes(0, discriminator("buy_exact_quote_in_v2" if buy else "sell_v2"))]
    if buy:
        data.append(equal_bytes(8, pack("<Q", buy_lamports)))
    return rule(PUMPSWAP, accounts, data)


def pumpswap_instruction(owner, settings, accounts, buy, amount, minimum):
    """Rebuild the direct PumpSwap V2 instruction for a single screened SOL pool."""
    if len(accounts) != 17 or accounts[4] != WSOL or accounts[9] not in (TOKEN, TOKEN_2022):
        raise ValueError("unsupported PumpSwap pair")
    if accounts[10] != TOKEN or accounts[11] != SYSTEM or accounts[16] != PUMPSWAP or min(amount, minimum) <= 0:
        raise ValueError("invalid PumpSwap instruction")
    keys = list(accounts)
    position = position_address(settings)
    keys[1] = position
    keys[5] = ata(position, keys[3], keys[9])
    keys[6] = capital_address(owner, settings) if buy else ata(position, WSOL)
    keys[12] = Pubkey.find_program_address([b"user_volume_accumulator", bytes(position)], PUMPSWAP)[0]
    writable = {0, 1, 5, 6, 7, 8, 12, 14}
    data = discriminator("buy_exact_quote_in_v2" if buy else "sell_v2") + pack("<QQ", amount, minimum)
    return Instruction(PUMPSWAP, data, [meta(k, i in writable, i == 1) for i, k in enumerate(keys)])


def unwrap_unused_capital(owner, settings):
    # The owner can unwrap independently even if the executor and Squads are offline.
    return Instruction(TOKEN, bytes([9]), [meta(capital_address(owner, settings), True),
                       meta(owner, True), meta(owner, signer=True)])

# Seeds are sequential per Squads Settings account. One enrollment installs both
# orientations and both supported token programs before the final funding step.
ORCA_BUY_A, ORCA_BUY_B, ORCA_SELL_A, ORCA_SELL_B = 1, 2, 3, 4
PUMP_BUY, PUMP_SELL, PUMP22_BUY, PUMP22_SELL, ACCOUNT_POLICY = 5, 6, 7, 8, 9


def enrollment(owner, session, index, treasury, cap, order_size, fee_reserve, account_rent, nonce_rent, creation_budget):
    if (owner == session or not owner.is_on_curve() or not session.is_on_curve()
            or not 0 < order_size <= cap or min(fee_reserve, account_rent, nonce_rent, creation_budget) <= 0):
        raise ValueError("invalid SOL authorization or funding breakdown")
    settings = settings_address(index)
    position = position_address(settings)
    batches = [[create_settings(owner, index, treasury)]]
    for seed, buy, a_to_b in ((ORCA_BUY_A, True, True), (ORCA_BUY_B, True, False),
                              (ORCA_SELL_A, False, True), (ORCA_SELL_B, False, False)):
        batches.append([create_policy(owner, settings, session, seed,
                        [whirlpool_rule(owner, settings, buy, a_to_b, order_size)])])
    for seed, token_program, buy in ((PUMP_BUY, TOKEN, True), (PUMP_SELL, TOKEN, False),
                                      (PUMP22_BUY, TOKEN_2022, True), (PUMP22_SELL, TOKEN_2022, False)):
        batches.append([create_policy(owner, settings, session, seed,
                        [pumpswap_rule(owner, settings, token_program, buy, order_size)])])
    batches.append([create_policy(owner, settings, session, ACCOUNT_POLICY, [
        settlement_rule(owner, settings), create_ata_rule(settings), create_ata_rule(settings, TOKEN_2022)])])
    # Only the last transaction needs the VPS co-signature. A relay may release
    # that signature only after it verifies finalized creation by this exact owner
    # and the installed policies. A global index race must abandon this plan.
    funding = list(create_nonce_account(owner, session, owner, nonce_rent + fee_reserve))
    funding.append(transfer(TransferParams(from_pubkey=owner, to_pubkey=position, lamports=creation_budget)))
    funding.extend(wrap_capital(owner, settings, cap, account_rent))
    batches.append(funding)
    return batches
