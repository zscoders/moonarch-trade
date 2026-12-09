// Moonarch vault ABI v2, little endian. All amounts are token base units.
#include <solana_sdk.h>
#include "addresses.h"

#define REQUIRE(x) do { if (!(x)) return ERROR_INVALID_ARGUMENT; } while (0)
#define TRY(x) do { uint64_t error = (x); if (error) return error; } while (0)
#define SAME(a,b) (sol_memcmp((a),(b),32)==0)
#define MAX_ACCOUNTS 116
#define BUY_UNITS 1000000ULL

static const SolPubkey system = {{0}};
static const uint8_t seed[] = "moonarch-vault";
static const uint8_t magic[8] = "MVLT0002";
typedef struct {
    uint8_t magic[8];
    SolPubkey owner, keeper, mint, pool;
    uint64_t sequence, screen, quantity, opened, budget;
    uint8_t enabled, strategy, bump, padding[5];
    uint64_t remaining;
} Vault;
_Static_assert(sizeof(Vault)==192, "unexpected vault layout");

typedef struct { uint64_t slot, epoch_start, epoch, leader_epoch, unix_time; } Clock;
extern uint64_t sol_get_clock_sysvar(Clock *);
static uint64_t word(const uint8_t *p) {
    uint64_t n; __builtin_memcpy(&n,p,8); return n;
}
static bool token_account(const SolAccountInfo *a,const SolPubkey *owner,const SolPubkey *mint) {
    // Classic SPL only. A third party cannot substitute an ancillary account.
    if (!SAME(a->owner,&spl) || a->data_len!=165 || a->data[108]!=1 ||
        !SAME(a->data,mint) || !SAME(a->data+32,owner)) return false;
    SolSignerSeed seeds[]={{owner->x,32},{spl.x,32},{mint->x,32}};
    SolPubkey expected; uint8_t bump;
    return !sol_try_find_program_address(seeds,3,&associated,&expected,&bump) && SAME(a->key,&expected);
}
static uint64_t balance(const SolAccountInfo *a) { return word(a->data+64); }

static uint64_t transfer(SolParameters *p, int src, int dest, int authority,
                         uint64_t amount,const SolSignerSeeds *signer) {
    SolAccountInfo *a=p->ka;
    SolAccountMeta metas[]={{a[src].key,true,false},{a[dest].key,true,false},{a[authority].key,false,true}};
    uint8_t data[9]={3};
    __builtin_memcpy(data+1,&amount,8);
    SolInstruction ix={(SolPubkey*)&spl,metas,3,data,sizeof(data)};
    return sol_invoke_signed(&ix,a,p->ka_num,signer,signer?1:0);
}

static uint64_t create(SolParameters *p, uint64_t rent, const SolSignerSeeds *signer) {
    SolAccountInfo *a=p->ka;
    REQUIRE(SAME(a[1].owner,&system) && a[1].data_len==0 && rent>0 && rent<=10000000);
    // Pre-funded PDA addresses can still be allocated by their rightful owner.
    if (rent>*a[1].lamports) {
        uint8_t data[12]={2};
        uint64_t topup=rent-*a[1].lamports;
        __builtin_memcpy(data+4,&topup,8);
        SolAccountMeta metas[]={{a[0].key,true,true},{a[1].key,true,false}};
        SolInstruction ix={(SolPubkey*)&system,metas,2,data,12};
        TRY(sol_invoke(&ix,a,p->ka_num));
    }
    SolAccountMeta meta={a[1].key,true,true};
    uint8_t allocate[12]={8};
    uint64_t size=sizeof(Vault);
    __builtin_memcpy(allocate+4,&size,8);
    SolInstruction ix={(SolPubkey*)&system,&meta,1,allocate,12};
    TRY(sol_invoke_signed(&ix,a,p->ka_num,signer,1));
    uint8_t assign[36]={1};
    __builtin_memcpy(assign+4,p->program_id,32);
    ix.data=assign; ix.data_len=36;
    return sol_invoke_signed(&ix,a,p->ka_num,signer,1);
}

static uint32_t delegate_tag(const SolAccountInfo *a) {
    uint32_t n; __builtin_memcpy(&n,a->data+72,4); return n;
}

// Owner, position PDA, keeper, system, owner USDC ATA, USDC mint, SPL Token.
static uint64_t configure(SolParameters *p) {
    SolAccountInfo *a=p->ka;
    REQUIRE(p->ka_num==7 && p->data_len==26 && p->data[1]<3 && SAME(a[3].key,&system) &&
        SAME(a[6].key,&spl) && !SAME(a[0].key,a[2].key) && !SAME(a[2].key,&system));
    SolSignerSeed seeds[]={{seed,sizeof(seed)-1},{a[0].key->x,32},{NULL,1}};
    SolPubkey expected; uint8_t bump;
    TRY(sol_try_find_program_address(seeds,2,p->program_id,&expected,&bump));
    REQUIRE(SAME(a[1].key,&expected) && token_account(&a[4],a[0].key,&usdc) &&
            SAME(a[5].key,&usdc) && (!delegate_tag(&a[4]) || SAME(a[4].data+76,a[1].key)));
    seeds[2].addr=&bump;
    SolSignerSeeds signer={seeds,3};
    Vault *v=(Vault*)a[1].data;
    uint64_t limit=word(p->data+2), prior=word(p->data+18);
    REQUIRE(limit>=20000000 && limit<=50000000);
    if (a[1].data_len==0) {
        REQUIRE(prior==0);
        TRY(create(p,word(p->data+10),&signer));
        __builtin_memcpy(v->magic,magic,8);
        v->owner=*a[0].key; v->bump=bump;
    } else {
        REQUIRE(SAME(a[1].owner,p->program_id) && a[1].data_len==sizeof(Vault) &&
            !sol_memcmp(v->magic,magic,8) && SAME(&v->owner,a[0].key) &&
            v->sequence==prior && (!v->quantity || v->strategy==p->data[1]));
    }
    // ApproveChecked grants this PDA only the selected number of USDC atoms.
    SolAccountMeta metas[]={{a[4].key,true,false},{a[5].key,false,false},
                            {a[1].key,false,false},{a[0].key,false,true}};
    uint8_t data[10]={13}; __builtin_memcpy(data+1,&limit,8); data[9]=6;
    SolInstruction approve={(SolPubkey*)&spl,metas,4,data,sizeof(data)};
    TRY(sol_invoke(&approve,a,p->ka_num));
    v->remaining=limit; v->budget=limit;
    v->keeper=*a[2].key; v->strategy=p->data[1]; v->enabled=1; v->sequence++;
    return SUCCESS;
}

// Accept only exact-in sequential Whirlpool and PumpSwap variants decoded by the Go builder.
static bool exact_route(SolParameters *p,uint64_t amount,uint64_t floor) {
    static const uint8_t direct[]={187,100,250,204,49,196,175,20};
    static const uint8_t shared[]={209,152,83,147,124,254,216,233};
    const uint8_t *r=p->data+41, *end=p->data+p->data_len;
    if(end-r<34) return false;
    SolAccountInfo *a=p->ka, *route=a+11;
    int auth=0,src=1,dst=2,mint=3;
    if(!sol_memcmp(r,shared,8)) {
        if(p->ka_num<24 || end-r<35) return false;
        auth=1; src=2; dst=5; mint=6; r++;
    } else if(sol_memcmp(r,direct,8)) return false;
    if(!SAME(route[auth].key,a[0].key) || !SAME(route[src].key,a[6].key) ||
       !SAME(route[dst].key,a[7].key) || !SAME(route[mint].key,a[2].key) ||
       !SAME(route[mint+1].key,a[3].key)) return false;
    r+=8;
    uint64_t quoted=word(r+8);
    unsigned slip=r[16] | ((unsigned)r[17]<<8);
    if(word(r)!=amount || !quoted || slip>50 || r[18] || r[19] || r[20] || r[21]) return false;
    uint64_t min=(quoted/10000)*(10000-slip)+(quoted%10000)*(10000-slip)/10000;
    if(min!=floor) return false;
    int hops=r[22];
    if(hops<1 || hops>3 || r[23] || r[24] || r[25]) return false;
    r+=26;
    for(int i=0;i<hops;i++) {
        if(end-r<5) return false;
        switch(*r++) {
            case 17: case 193: case 194: if(*r++>1) return false; break;
            case 47: if(end-r<6 || *r++>1 || *r++!=0) return false; break;
            case 72: case 73: case 92: case 93: case 99: case 100: break;
            default: return false;
        }
        if(end-r<4 || r[0]!=0x10 || r[1]!=0x27 || r[2]!=i || r[3]!=i+1) return false;
        r+=4;
    }
    return r==end;
}

// Keeper, vault, input/output mints, user input/output ATAs, keeper input/output
// ATAs, SPL, Jupiter, screened pool, then Jupiter's exact-in account list.
static uint64_t swap(SolParameters *p,Vault *v,const SolSignerSeeds *signer) {
    SolAccountInfo *a=p->ka;
    REQUIRE(v->enabled && SAME(&v->keeper,a[0].key) && p->ka_num>=22 && p->data_len>=50 &&
        word(p->data+1)==v->sequence && SAME(a[8].key,&spl) && SAME(a[9].key,&jupiter));
    REQUIRE(SAME(a[2].owner,&spl) && SAME(a[3].owner,&spl) && !SAME(a[2].key,a[3].key));
    bool buy=SAME(a[2].key,&usdc);
    REQUIRE(token_account(&a[4],buy ? &v->owner : a[1].key,a[2].key) &&
            token_account(&a[5],buy ? a[1].key : &v->owner,a[3].key) &&
            token_account(&a[6],a[0].key,a[2].key) && token_account(&a[7],a[0].key,a[3].key));
    uint64_t screen=word(p->data+9), amount=word(p->data+17), floor=word(p->data+25), expiry=word(p->data+33);
    Clock clock;
    TRY(sol_get_clock_sysvar(&clock));
    REQUIRE(amount && floor && expiry>=clock.unix_time && expiry<=clock.unix_time+90);
    REQUIRE(exact_route(p,amount,floor) && (SAME(a[10].owner,&whirlpool) || SAME(a[10].owner,&pumpswap)));
    if (buy) {
        REQUIRE(!v->quantity && screen>v->screen && amount==BUY_UNITS && a[3].data_len==82 &&
            a[3].data[45]==1 && !a[3].data[0] && !a[3].data[46]);
        REQUIRE(v->remaining>=amount && delegate_tag(&a[4])==1 && SAME(a[4].data+76,a[1].key) &&
                word(a[4].data+121)>=amount);
        v->remaining-=amount;
    } else {
        REQUIRE(SAME(a[3].key,&usdc) && SAME(&v->mint,a[2].key) &&
                amount==v->quantity && screen==v->screen);
    }
    uint64_t input_before=balance(&a[6]), output_before=balance(&a[7]);
    SolAccountMeta *metas=(void*)(HEAP_START_ADDRESS+sizeof(SolAccountInfo)*MAX_ACCOUNTS);
    bool has_pool=false, has_source=false, has_dest=false;
    for (int i=11;i<p->ka_num;i++) {
        REQUIRE(!SAME(a[i].key,a[1].key) && !SAME(a[i].key,a[4].key) && !SAME(a[i].key,a[5].key));
        const SolPubkey *key=a[i].key;
        if(a[i].executable) {
            REQUIRE(SAME(key,&jupiter) || SAME(key,&spl) || SAME(key,&system) || SAME(key,&associated) ||
                SAME(key,&whirlpool) || SAME(key,&pumpswap) || SAME(key,&pump_fees) || SAME(key,&token2022) || SAME(key,&memo));
        }
        bool keeper=SAME(key,a[0].key);
        REQUIRE(!a[i].is_signer || keeper);
        metas[i-11]=(SolAccountMeta){a[i].key,!keeper && a[i].is_writable,keeper};
        has_pool |= SAME(a[i].key,a[10].key) && a[i].is_writable;
        has_source |= SAME(a[i].key,a[6].key) && a[i].is_writable;
        has_dest |= SAME(a[i].key,a[7].key) && a[i].is_writable;
    }
    REQUIRE(has_pool && has_source && has_dest);
    TRY(transfer(p,4,6,1,amount,signer));
    // The router receives the keeper's signature only. No vault signing seeds
    // cross this boundary. All legs revert if the output check or return fails.
    SolInstruction route={a[9].key,metas,p->ka_num-11,(uint8_t*)p->data+41,p->data_len-41};
    TRY(sol_invoke(&route,a,p->ka_num));
    REQUIRE(balance(&a[6])==input_before && balance(&a[7])>=output_before);
    uint64_t received=balance(&a[7])-output_before;
    REQUIRE(received>=floor && received<=0x7fffffffffffffffULL);
    TRY(transfer(p,7,5,0,received,NULL));
    if(buy) {
        v->mint=*a[3].key; v->pool=*a[10].key; v->quantity=received;
        v->screen=screen; v->opened=clock.unix_time;
    } else {
        v->quantity=0; v->mint=system; v->pool=system; v->opened=0;
    }
    v->sequence++;
    return SUCCESS;
}

uint64_t entrypoint(const uint8_t *input) {
    SolParameters p={.ka=(void*)HEAP_START_ADDRESS};
    REQUIRE(sol_deserialize(input,&p,MAX_ACCOUNTS) && p.ka_num>=2 && p.ka_num<=MAX_ACCOUNTS &&
            p.data_len && p.ka[0].is_signer && p.ka[1].is_writable);
    if(p.data[0]==0) return configure(&p);
    SolAccountInfo *a=p.ka;
    REQUIRE(a[1].data_len==sizeof(Vault) && SAME(a[1].owner,p.program_id));
    Vault *v=(Vault*)a[1].data;
    REQUIRE(!sol_memcmp(v->magic,magic,8));
    SolSignerSeed seeds[]={{seed,sizeof(seed)-1},{v->owner.x,32},{&v->bump,1}};
    SolSignerSeeds signer={seeds,3};
    if(p.data[0]==3) return swap(&p,v,&signer);
    REQUIRE(SAME(&v->owner,a[0].key) && p.data_len==1);
    if(p.data[0]==1) {
        REQUIRE(p.ka_num==4 && SAME(a[3].key,&spl));
        SolSignerSeed ata_seeds[]={{v->owner.x,32},{spl.x,32},{usdc.x,32}};
        SolPubkey expected; uint8_t bump;
        TRY(sol_try_find_program_address(ata_seeds,3,&associated,&expected,&bump));
        REQUIRE(SAME(a[2].key,&expected));
        // A closed, frozen or reassigned account must never trap a position.
        if(token_account(&a[2],&v->owner,&usdc) && delegate_tag(&a[2])==1 && SAME(a[2].data+76,a[1].key)) {
            SolAccountMeta metas[]={{a[2].key,true,false},{a[0].key,false,true}};
            uint8_t data=5;
            SolInstruction revoke={(SolPubkey*)&spl,metas,2,&data,1};
            TRY(sol_invoke(&revoke,a,p.ka_num));
        }
    } else {
        // Owner withdrawal also stops the mandate. No quote or keeper needed.
        REQUIRE(p.data[0]==2 && p.ka_num==6 && SAME(a[5].key,&spl) &&
            token_account(&a[3],a[1].key,a[2].key) && token_account(&a[4],a[0].key,a[2].key));
        uint64_t n=balance(&a[3]);
        if(n) TRY(transfer(&p,3,4,1,n,&signer));
        if(SAME(a[2].key,&v->mint)) { v->quantity=0; v->mint=system; v->pool=system; v->opened=0; }
    }
    v->remaining=0; v->enabled=0; v->sequence++;
    return SUCCESS;
}
