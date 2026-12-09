"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { Buffer } from "buffer";
import type { VersionedTransaction } from "@solana/web3.js";
import { Badge, Button, Card, CardHeader, Field, Input, Note, Select } from "../ui/components";
import { paperStrategies, strategyName } from "../auto-trade/paper";
import type { SigningWallet, WalletExecution } from "./phantom-trading";

type Controls = {
  owner: string; legacy: boolean; remainingAtoms: string; allowanceAtoms: string; delegate?: string; frozen: boolean; usdcUnavailable: boolean;
  address: string; exists: boolean; enabled: boolean; canStart: boolean; program: string; executor: string;
  strategy: number; rent: number; sequence: string; blockhash: string; usdcAtoms: string; mint?: string;
};
type View = { controls: Controls; activity: { status: string; exitReason?: string; trades: WalletExecution[] | null } };
type Provider = SigningWallet & {
  signAndSendTransaction?: (tx: VersionedTransaction) => Promise<{ signature: string }>;
};
type Action = "approve" | "stop" | "withdraw";
const USD = "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v";
const strategies = paperStrategies;

const workerStatus: Record<string,string> = {
  AWAITING_AUTHORIZATION: "Waiting for Phantom approval to finalize.",
  LIMIT_REACHED: "The spending limit has been reached. Approve a new limit to continue buying.",
  APPROVAL_REQUIRED: "Buying is paused until you renew the USDC approval in Phantom.",
  INSUFFICIENT_USDC: "Buying is paused until your wallet has at least 1 USDC.",
  USDC_UNAVAILABLE: "The wallet’s USDC account is unavailable for buys.",
  USDC_FROZEN: "Your USDC account is frozen.",
  WATCHING: "Watching for a qualifying entry.",
  MONITORING_POSITION: "Monitoring the open position.",
  EXIT_AWAITING_ROUTE: "Exit requested. Retrying the full sale as soon as a quote is available.",
  SELL_QUOTE_UNAVAILABLE: "Waiting for a sell quote.",
  ROUTE_UNAVAILABLE: "Waiting for a route that meets the swap limits.",
  CHAIN_UNAVAILABLE: "Waiting for finalized Solana data.",
  RECONCILING: "Checking the previous transaction on Solana.",
};
const exitReason: Record<string,string> = {
  RESERVE_OUTFLOW: "Both pool reserves fell at least 15% from entry.",
  SECURITY_STALE: "The latest security observation expired.",
  SECURITY_BLOCK: "The pool no longer passes the security checks.",
};

// Construct the owner instructions locally. The API supplies chain state and
// a recent blockhash. No serialized provider transaction is signed here.
async function ownerTransaction(c: Controls, address: string, action: Action, strategy: number, amount: number) {
  const { PublicKey, TransactionInstruction, TransactionMessage, VersionedTransaction, SystemProgram } = await import("@solana/web3.js");
  const owner = new PublicKey(address), program = new PublicKey(c.program);
  const [vault] = PublicKey.findProgramAddressSync([Buffer.from("moonarch-vault"), owner.toBuffer()], program);
  if (address !== c.owner || vault.toBase58() !== c.address) throw Error("Vault address mismatch.");
  const spl = new PublicKey("TokenkegQfeZyiNwAJbNbGKPFXCWuBvf9Ss623VQ5DA");
  const associated = new PublicKey("ATokenGPvbdGVxr1b2hvZbsiqW5xWH25efTNsLJA8knL");
  const usd = new PublicKey(USD);
  const key = (pubkey: typeof owner, isWritable = false, isSigner = false) => ({ pubkey, isWritable, isSigner });
  const instructions: InstanceType<typeof TransactionInstruction>[] = [];
  function ata(who: typeof owner, mint: typeof usd, create: boolean) {
    const [account] = PublicKey.findProgramAddressSync([who.toBuffer(), spl.toBuffer(), mint.toBuffer()], associated);
    if (create) instructions.push(new TransactionInstruction({ programId: associated, data: Buffer.from([1]),
      keys: [key(owner,true,true),key(account,true),key(who),key(mint),key(SystemProgram.programId),key(spl)] }));
    return key(account,true);
  }
  const base = [key(owner,true,true),key(vault,true)];
  if (action === "approve") {
    if (c.legacy || !c.canStart || c.usdcUnavailable || c.frozen || (c.delegate && c.delegate !== c.address) ||
        strategy < 0 || strategy >= strategies.length || (c.mint && strategy !== c.strategy) ||
        !Number.isSafeInteger(amount) || amount < 20_000_000 || amount > 50_000_000) {
      throw Error("Check the USDC limit, current delegate and selected strategy.");
    }
    const data = Buffer.alloc(26);
    data[1] = strategy;
    const words = new DataView(data.buffer, data.byteOffset, data.byteLength);
    words.setBigUint64(2,BigInt(amount),true);
    words.setBigUint64(10,BigInt(c.rent),true);
    words.setBigUint64(18,BigInt(c.sequence),true);
    const source = ata(owner,usd,true);
    instructions.push(new TransactionInstruction({programId:program,data,keys:[...base,key(new PublicKey(c.executor)),key(SystemProgram.programId),source,key(usd),key(spl)]}));
  } else {
    const stopKeys = c.legacy ? base : [...base,ata(owner,usd,false),key(spl)];
    instructions.push(new TransactionInstruction({programId:program,data:Buffer.from([1]),keys:stopKeys}));
    if (action === "withdraw") {
      const mints = c.legacy ? [usd] : [];
      if (c.mint) mints.push(new PublicKey(c.mint));
      for (const mint of mints) {
        const source=ata(vault,mint,false), destination=ata(owner,mint,true);
        instructions.push(new TransactionInstruction({programId:program,data:Buffer.from([2]),keys:[...base,key(mint),source,destination,key(spl)]}));
      }
    }
  }
  return new VersionedTransaction(new TransactionMessage({payerKey:owner,recentBlockhash:c.blockhash,instructions}).compileToV0Message());
}

export function VaultTrading({address,provider,request}: {
  address: string; provider: () => Provider | undefined; request:(p: Record<string,unknown>)=>Promise<unknown>;
}) {
  const [view,setView]=useState<View|null>(null);
  const [strategy,setStrategy]=useState<(typeof strategies)[number] | null>(null);
  const [amount,setAmount]=useState("20");
  const [busy,setBusy]=useState(false);
  const [message,setMessage]=useState("");
  const [signature,setSignature]=useState("");
  const current = useRef(request);
  useEffect(()=>{current.current=request;},[request]);
  const load=useCallback(async(register=false)=>await current.current({action:register?"register-vault":"vault-controls",address}) as View,[address]);
  useEffect(()=>{
    let active=true;
    const refresh=()=>void load().then(v=>{if(active)setView(v);}).catch(()=>{if(active)setMessage("Could not refresh the trading authorization.");});
    refresh();const timer=setInterval(refresh,8000);
    return ()=>{active=false;clearInterval(timer);};
  },[load]);
  async function change(action:Action) {
    setBusy(true);setMessage("");setSignature("");
    try {
      const v=await load(action==="approve");
      setView(v);
      const tx=await ownerTransaction(v.controls,address,action,v.controls.mint || !strategy ? v.controls.strategy : strategies.indexOf(strategy),Math.round(Number(amount)*1e6));
      const phantom=provider();
      if(!phantom?.isPhantom || phantom.publicKey?.toString()!==address || !phantom.signAndSendTransaction) throw Error("Connect the owner Phantom wallet to authorize this action.");
      const sent=await phantom.signAndSendTransaction(tx);
      setSignature(sent.signature);setMessage("Submitted. Your balances and trading status update after finalization.");
    } catch(e){setMessage(e instanceof Error?e.message:"Phantom request failed.");}
    finally{setBusy(false);}
  }
  const c=view?.controls;
  const conflict = !!c?.delegate && c.delegate !== c.address;
  const usdc = (atoms: string) => (Number(BigInt(atoms)) / 1e6).toLocaleString(undefined,{maximumFractionDigits:6});
  return <Card id="vault-trading"><CardHeader title="24/7 Phantom trading"><Badge tone={c?.enabled && !c.legacy?"good":""}>{c?.legacy?"LEGACY RECOVERY":c?.enabled?"ENABLED":c?.exists?"STOPPED":"SOLANA MAINNET"}</Badge></CardHeader>
    {c?.legacy ? <Note>This program holds funds from an earlier deposit. Stop trading and withdraw them to the connected Phantom wallet.</Note> :
      <Note>Set a total USDC buy limit for this Solana wallet. The VPS spends 1 USDC per qualifying BUY while you are offline. The program holds the purchased token until SELL and sends the proceeds directly to your wallet in USDC. Sales never refill the limit. A liquidity withdrawal can prevent an exit.</Note>}
    {c && <><p>{c.legacy?"Program balance":"Phantom wallet balance"} · {usdc(c.usdcAtoms)} USDC</p>
      {!c.legacy && c.exists && <p>Remaining buy authorization · {usdc(BigInt(c.remainingAtoms)<BigInt(c.allowanceAtoms) ? c.remainingAtoms : c.allowanceAtoms)} USDC</p>}
      {c.mint && <p className="wallet-address">Open position · {c.mint}</p>}
      {c.enabled && !c.legacy && <p>{strategyName(strategies[c.strategy])} · {c.canStart ? (workerStatus[view?.activity.status ?? ""] ?? view?.activity.status) : "VPS trading disabled."}</p>}
      {c.enabled && view?.activity.exitReason && <Note>{exitReason[view.activity.exitReason] ?? view.activity.exitReason.replaceAll("_"," ")}</Note>}
      {c.canStart && <>
        <Field>Strategy<Select value={c.mint ? strategies[c.strategy] : (strategy ?? strategies[c.strategy])} disabled={!!c.mint} onChange={e=>setStrategy(strategies.find(s=>s===e.target.value) ?? strategies[0])}>{strategies.map(s=><option key={s} value={s}>{strategyName(s)}</option>)}</Select></Field>
        <Field>Total buy authorization (USDC)<Input type="number" min={20} max={50} step="0.01" value={amount} onChange={e=>setAmount(e.target.value)}/></Field>
        {conflict && <Note>Your USDC account already has another delegate. Revoke its permission in your wallet before enabling Moonarch.</Note>}
        {c.usdcUnavailable && <Note>The USDC account cannot be used by this wallet. You can still stop and return an open position.</Note>}
        {c.frozen && <Note>Your USDC account is frozen.</Note>}
        {BigInt(c.usdcAtoms)<BigInt(1_000_000) && <Note>Each BUY needs 1 USDC in this wallet. Native SOL pays for your approval transaction and account creation.</Note>}
        <Button disabled={busy || conflict || c.usdcUnavailable || c.frozen || !Number.isFinite(Number(amount)) || Number(amount)<20 || Number(amount)>50} onClick={()=>void change("approve")}>{c.enabled?"Replace buy authorization":"Approve in Phantom and start"}</Button>
      </>}
      {c.enabled && <Button disabled={busy} onClick={()=>void change("stop")}>Stop 24/7 trading</Button>}
      {c.exists && (c.mint || c.legacy) && <Button disabled={busy} onClick={()=>void change("withdraw")}>{c.legacy?"Stop and withdraw to Phantom":"Stop and return position token to Phantom"}</Button>}
      {!c.canStart && !c.enabled && !c.legacy && <Note>New authorizations are disabled on this deployment.</Note>}
      {view?.activity.trades?.map(t=><p key={t.Signature}>{t.Side} · {t.State} · <a href={'https://explorer.solana.com/tx/'+t.Signature} target="_blank" rel="noreferrer">Transaction</a></p>)}
    </>}
    {message && <p role="status">{message}</p>}{signature && <a href={'https://explorer.solana.com/tx/'+signature} target="_blank" rel="noreferrer">View submitted transaction</a>}
  </Card>;
}
