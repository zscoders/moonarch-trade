// LiteSVM fixture. Exchanges between two test reserves using the legacy SPL program.
#include <solana_sdk.h>

uint64_t entrypoint(const uint8_t *input) {
    SolAccountInfo a[13];
    SolParameters p={.ka=a};
    if(!sol_deserialize(input,&p,13) || p.ka_num!=13 || p.data_len!=39) return ERROR_INVALID_ARGUMENT;
    SolSignerSeed seeds[]={{(uint8_t*)"reserve",7},{NULL,1}};
    SolPubkey reserve;
    uint8_t bump;
    if(sol_try_find_program_address(seeds,1,p.program_id,&reserve,&bump)) return ERROR_INVALID_ARGUMENT;
    if(sol_memcmp(&reserve,a[10].key,32)) {
        seeds[0]=(SolSignerSeed){(uint8_t*)"second",6};
        if(sol_try_find_program_address(seeds,1,p.program_id,&reserve,&bump) || sol_memcmp(&reserve,a[10].key,32)) return ERROR_INVALID_ARGUMENT;
    }
    seeds[1].addr=&bump;
    SolSignerSeeds signer={seeds,2};
    uint8_t data[9]={3};
    __builtin_memcpy(data+1,p.data+8,8);
    SolAccountMeta debit[]={{a[1].key,true,false},{a[11].key,true,false},{a[0].key,false,true}};
    SolInstruction transfer={a[5].key,debit,3,data,9};
    uint64_t err=sol_invoke(&transfer,a,13);
    if(err) return err;
    __builtin_memcpy(data+1,p.data+16,8);
    SolAccountMeta credit[]={{a[12].key,true,false},{a[2].key,true,false},{a[10].key,false,true}};
    transfer.accounts=credit;
    return sol_invoke_signed(&transfer,a,13,&signer,1);
}
