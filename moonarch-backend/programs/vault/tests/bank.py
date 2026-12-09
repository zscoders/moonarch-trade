"""Exercise compiled vault instructions with the real SPL Token program in LiteSVM."""
from pathlib import Path
from hashlib import sha256
import re
from struct import pack, unpack_from
import sys
from solders.account import Account
from solders.compute_budget import set_compute_unit_limit
from solders.clock import Clock
from solders.instruction import Instruction, AccountMeta
from solders.keypair import Keypair
from solders.litesvm import LiteSVM
from solders.message import Message
from solders.pubkey import Pubkey
from solders.transaction import Transaction
from solders.transaction_metadata import FailedTransactionMetadata

out = Path(sys.argv[1])
release = (Path(__file__).resolve().parents[3] / "internal/execution/vault.go").read_text()
binary = (out / "moonarch_vault.so").read_bytes()
assert sha256(binary).hexdigest() == re.search(r'const vaultCodeSHA256 = "([a-f0-9]+)"',release).group(1)
assert len(binary) == int(re.search(r'const vaultCodeBytes = (\d+)',release).group(1))
bank = LiteSVM()
bank.set_clock(Clock(1,1_790_000_000,1,1,1_790_000_010))
program = Pubkey.new_unique()
router = Pubkey.from_string("JUP6LkbZbjS1jKKwapdHNy74zcZ3tLUZoi5QNyVTaV4")
spl = Pubkey.from_string("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA")
associated = Pubkey.from_string("ATokenGPvbdGVxr1b2hvZbsiqW5xWH25efTNsLJA8knL")
usd = Pubkey.from_string("EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v")
token = Pubkey.new_unique()
system = Pubkey.default()
bank.add_program_from_file(program, out / "moonarch_vault.so")
bank.add_program_from_file(router, out / "test_router.so")
owner, keeper, other = Keypair(), Keypair(), Keypair()
for signer in (owner, keeper, other):
    bank.airdrop(signer.pubkey(), 1_000_000_000)
vault = Pubkey.find_program_address([b"moonarch-vault", bytes(owner.pubkey())], program)[0]
pool = Pubkey.find_program_address([b"reserve"], router)[0]
second_pool = Pubkey.find_program_address([b"second"],router)[0]
for market in (pool, second_pool):
    bank.set_account(market, Account(10_000_000, bytes(32), Pubkey.from_string("whirLbMiicVdio4qvUfM5KAg6Ct8VwpYzGff3uctyCc")))
event = Pubkey.find_program_address([b"__event_authority"], router)[0]
for mint in (usd, token):
    data = bytearray(82)
    data[44:46] = bytes([6, 1])
    bank.set_account(mint, Account(10_000_000, bytes(data), spl))
def ata(who, mint):
    return Pubkey.find_program_address([bytes(who), bytes(spl), bytes(mint)], associated)[0]
def seed_account(who, mint, amount):
    data = bytes(mint) + bytes(who) + pack("<Q", amount) + bytes(36) + b'\x01' + bytes(56)
    bank.set_account(ata(who, mint), Account(10_000_000, data, spl))
def amount(who, mint):
    return unpack_from("<Q", bank.get_account(ata(who, mint)).data, 64)[0]
for mint in (usd,token):
    for who, balance in [(owner.pubkey(),60_000_000 if mint==usd else 0),(keeper.pubkey(),0),(vault,0),(pool,500_000_000),(second_pool,500_000_000),(other.pubkey(),0)]:
        seed_account(who, mint, balance)
def key(k, writable=False, signer=False):
    return AccountMeta(k, signer, writable)
def send(signer, data, accounts, succeeds=True, program_id=program):
    bank.expire_blockhash()
    instructions = [set_compute_unit_limit(1_000_000),Instruction(program_id,data,accounts)]
    tx = Transaction([signer], Message(instructions, signer.pubkey()), bank.latest_blockhash())
    result = bank.send_transaction(tx)
    failed = isinstance(result,FailedTransactionMetadata)
    assert failed != succeeds, result

def base(signer):
    return [key(signer.pubkey(),True,True),key(vault,True)]
def configure(limit, sequence, succeeds=True):
    data = pack("<BBQQQ",0,1,limit,bank.minimum_balance_for_rent_exemption(192),sequence)
    accounts = base(owner)+[key(keeper.pubkey()),key(system),key(ata(owner.pubkey(),usd),True),key(usd),key(spl)]
    send(owner,data,accounts,succeeds)
def seq():
    return unpack_from("<Q",bank.get_account(vault).data,136)[0]
def swap(signer,sequence,screen,src,dst,spent,received,succeeds=True,market=pool,destination=None,source=None):
    floor = received
    data = pack("<BQQQQQ",3,sequence,screen,spent,floor,bank.get_clock().unix_timestamp+20)
    # Direct route_v2, one PumpSwap-compatible route step, no fees/slippage.
    route=bytes([187,100,250,204,49,196,175,20])+pack("<QQHII",spent,received,0,0,1)+pack("<BHBB",72,10000,0,1)
    accounts=[key(signer.pubkey(),True,True),key(vault,True),key(src),key(dst)]
    source = source or (owner.pubkey() if src==usd else vault)
    destination = destination or (owner.pubkey() if dst==usd else vault)
    accounts += [key(ata(source,src),True),key(ata(destination,dst),True),key(ata(signer.pubkey(),src),True),key(ata(signer.pubkey(),dst),True)]
    accounts += [key(spl),key(router),key(market),key(signer.pubkey(),False,True),key(ata(signer.pubkey(),src),True),key(ata(signer.pubkey(),dst),True),key(src),key(dst),key(spl),key(spl),key(router),key(event),key(router),key(market,True),key(ata(market,src),True),key(ata(market,dst),True)]
    send(signer,data+route,accounts,succeeds)

def withdraw(signer,mint,destination,succeeds=True):
    send(signer,b'\x02',base(signer)+[key(mint),key(ata(vault,mint),True),key(ata(destination,mint),True),key(spl)],succeeds)

def stop(signer,succeeds=True):
    send(signer,b'\x01',base(signer)+[key(ata(owner.pubkey(),usd),True),key(spl)],succeeds)
def approve_spl(delegate,limit):
    send(owner,b'\x04'+pack('<Q',limit),[key(ata(owner.pubkey(),usd),True),key(delegate),key(owner.pubkey(),False,True)],program_id=spl)
def revoke_spl():
    send(owner,b'\x05',[key(ata(owner.pubkey(),usd),True),key(owner.pubkey(),False,True)],program_id=spl)
def permission():
    data=bank.get_account(ata(owner.pubkey(),usd)).data
    if unpack_from('<I',data,72)[0]==0: return None,0
    return Pubkey.from_bytes(data[76:108]),unpack_from('<Q',data,121)[0]
def remaining():
    return unpack_from('<Q',bank.get_account(vault).data,184)[0]

approve_spl(other.pubkey(),3_000_000)
configure(20_000_000,0,False)
assert permission()==(other.pubkey(),3_000_000)
revoke_spl()
configure(51_000_000,0,False)
configure(20_000_000,0)
assert seq()==1 and amount(vault,usd)==0 and amount(owner.pubkey(),usd)==60_000_000
assert remaining()==20_000_000 and permission()==(vault,20_000_000)
configure(20_000_000,0,False)
swap(other,1,100,usd,token,1_000_000,800_000,False)
swap(keeper,1,100,usd,token,2_000_000,800_000,False)
swap(keeper,1,100,usd,token,1_000_000,800_000,False,destination=other.pubkey())
swap(keeper,1,100,usd,token,1_000_000,502_000_000,False)
assert remaining()==20_000_000 and permission()==(vault,20_000_000)
swap(keeper,1,100,usd,token,1_000_000,800_000)
assert seq()==2 and amount(vault,token)==800_000 and amount(keeper.pubkey(),token)==0
assert amount(owner.pubkey(),usd)==59_000_000 and remaining()==19_000_000 and permission()==(vault,19_000_000)
swap(keeper,1,100,usd,token,1_000_000,800_000,False)
swap(keeper,2,101,usd,token,1_000_000,800_000,False)
swap(keeper,2,100,token,usd,800_000,502_000_000,False)
swap(keeper,2,100,token,usd,800_000,1_040_000,False,destination=other.pubkey())
assert amount(vault,token)==800_000 and seq()==2
# External USDC revocation stops buying, even with a live keeper and an open token.
revoke_spl()
swap(keeper,2,100,token,usd,800_000,1_040_000,market=second_pool)
assert amount(owner.pubkey(),usd)==60_040_000 and amount(vault,usd)==0 and amount(keeper.pubkey(),usd)==0
assert remaining()==19_000_000 and seq()==3
swap(keeper,3,101,usd,token,1_000_000,900_000,False)
configure(20_000_000,seq())
swap(keeper,seq(),101,usd,token,1_000_000,900_000)
stop(other,False)
stop(owner)
assert remaining()==0 and permission()==(None,0)
swap(keeper,seq(),101,token,usd,900_000,1_000_000,False)
withdraw(other,token,other.pubkey(),False)
withdraw(owner,token,other.pubkey(),False)
withdraw(owner,token,owner.pubkey())
assert amount(owner.pubkey(),token)==900_000 and amount(owner.pubkey(),usd)==59_040_000
assert amount(vault,token)==0 and amount(vault,usd)==0
# A sale, restart, new day, or larger external SPL approval cannot refill the cap.
configure(20_000_000,seq())
for screen in range(102,122):
    swap(keeper,seq(),screen,usd,token,1_000_000,900_000)
    swap(keeper,seq(),screen,token,usd,900_000,1_000_000)
assert remaining()==0 and permission()==(None,0)
approve_spl(vault,50_000_000)
bank.set_clock(Clock(2,1_790_000_000,1,1,1_790_086_411))
swap(keeper,seq(),122,usd,token,1_000_000,900_000,False)
configure(20_000_000,seq())
swap(keeper,seq(),122,usd,token,1_000_000,900_000)
approve_spl(other.pubkey(),1_000_000)
stop(owner)
assert permission()==(other.pubkey(),1_000_000)
withdraw(owner,token,owner.pubkey())
# Another registered wallet can grant the same keeper its own independent cap.
second_owner = other.pubkey()
second_vault = Pubkey.find_program_address([b"moonarch-vault", bytes(second_owner)], program)[0]
seed_account(second_owner,usd,5_000_000)
accounts = [key(second_owner,True,True),key(second_vault,True),key(keeper.pubkey()),key(system),
            key(ata(second_owner,usd),True),key(usd),key(spl)]
send(other,pack("<BBQQQ",0,2,30_000_000,bank.minimum_balance_for_rent_exemption(192),0),accounts)
assert amount(second_owner,usd)==5_000_000 and unpack_from('<Q',bank.get_account(second_vault).data,184)[0]==30_000_000
revoke_spl()
configure(20_000_000,seq())
swap(keeper,seq(),123,usd,token,1_000_000,900_000,False,source=second_owner)
assert amount(second_owner,usd)==5_000_000 and remaining()==20_000_000
print("Passed delegated USDC lifecycle: zero deposit, capped buys, owner proceeds, independent exits, stop, recovery, replay and rollback.")
