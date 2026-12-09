"use client";

import { useRef, useState } from "react";
import { Button, Card, CardHeader, Field, Input, Note } from "../ui/components";
import type { SignerLimits } from "./autonomous-trading";

export type MessageWallet = {
  publicKey?: { toString(): string };
  signMessage(message: Uint8Array, encoding: "utf8"): Promise<{ signature: Uint8Array }>;
};
type Challenge = { id: string; message: string; publicKey: string; needsKey: boolean; expiresAt: string };
const base64 = (data: Uint8Array) => btoa(String.fromCharCode(...data));
const bytes = (text: string) => Uint8Array.from(atob(text), c => c.charCodeAt(0));

export function SignerEnrollment({ address, limits, provider, request, onSaved }: {
  address: string;
  limits?: SignerLimits | null;
  provider: () => MessageWallet | undefined;
  request: (payload: Record<string, unknown>) => Promise<unknown>;
  onSaved: () => void;
}) {
  const secret = useRef<HTMLInputElement>(null);
  const [daily, setDaily] = useState(String((limits?.dailyBuyUsdcAtoms ?? 20_000_000) / 1e6));
  const [perBuy, setPerBuy] = useState(String((limits?.maxBuyUsdcAtoms ?? 1_000_000) / 1e6));
  const [slippage, setSlippage] = useState(String((limits?.slippageBps ?? 50) / 100));
  const [transactions, setTransactions] = useState(String(limits?.maxTransactions24h ?? 100));
  const [accepted, setAccepted] = useState(false);
  const [busy, setBusy] = useState(false);
  const [message, setMessage] = useState("");
  const valid = [daily, perBuy, slippage, transactions].every(v => v.trim() !== "" && Number.isFinite(Number(v))) &&
    Number(perBuy) >= 1 && Number(daily) >= Number(perBuy) && Number(daily) <= 50 &&
    Number(slippage) >= 0.01 && Number(slippage) <= 0.5 &&
    Number.isInteger(Number(transactions)) && Number(transactions) >= 2 && Number(transactions) <= 1000;

  async function save() {
    if (busy || !valid || !accepted) return;
    setBusy(true); setMessage("");
    try {
      const wallet = provider();
      if (wallet?.publicKey?.toString() !== address) throw Error("Select this account in Phantom and connect again.");
      const challenge = await request({ action: "signer-challenge", address, limits: {
        wallet: address, maxBuyUsdcAtoms: Math.round(Number(perBuy) * 1e6),
        dailyBuyUsdcAtoms: Math.round(Number(daily) * 1e6), slippageBps: Math.round(Number(slippage) * 100),
        maxTransactions24h: Number(transactions),
      } }) as Challenge;
      let ciphertext: string | undefined;
      if (challenge.needsKey) {
        const value = secret.current?.value.trim() ?? "";
        if (!/^[1-9A-HJ-NP-Za-km-z]{80,90}$/.test(value)) throw Error("Enter the exported Solana account private key, not a recovery phrase.");
        const key = await crypto.subtle.importKey("spki", bytes(challenge.publicKey), { name: "RSA-OAEP", hash: "SHA-256" }, false, ["encrypt"]);
        const raw = new TextEncoder().encode(value);
        try {
          ciphertext = base64(new Uint8Array(await crypto.subtle.encrypt({ name: "RSA-OAEP", label: new TextEncoder().encode(challenge.id) }, key, raw)));
        } finally {
          raw.fill(0);
          if (secret.current) secret.current.value = "";
        }
      }
      if (wallet.publicKey?.toString() !== address) throw Error("Phantom account changed. Connect again.");
      const proof = await wallet.signMessage(new TextEncoder().encode(challenge.message), "utf8");
      if (wallet.publicKey?.toString() !== address) throw Error("Phantom account changed. Connect again.");
      await request({ action: "signer-enroll", address, id: challenge.id, signature: base64(proof.signature), ciphertext });
      setMessage("Wallet limits saved. Use Start autonomous trading below to enable the bot.");
      onSaved();
    } catch (error) {
      setMessage(error instanceof Error ? error.message : "Could not save wallet settings.");
    } finally {
      if (secret.current) secret.current.value = "";
      setBusy(false);
    }
  }
  return <Card>
    <CardHeader title={limits ? "Signer limits for this wallet" : "Set up this wallet for 24/7 trading"} />
    <p className="wallet-address">{address}</p>
    <Note>Each wallet has its own key, limits and trading history. Current strategies buy 1 USDC per entry. Limits include failed signed attempts and use a rolling 24-hour window.</Note>
    {!limits && <Field>Solana account private key<Input ref={secret} type="password" autoComplete="off" spellCheck={false} disabled={busy} aria-label="Solana account private key" /></Field>}
    <Field>Maximum per buy (USDC)<Input type="number" min="1" max="50" step="0.01" value={perBuy} disabled={busy} onChange={e => setPerBuy(e.target.value)} /></Field>
    <Field>Maximum buys per 24 hours (USDC)<Input type="number" min="1" max="50" step="0.01" value={daily} disabled={busy} onChange={e => setDaily(e.target.value)} /></Field>
    <Field>Maximum slippage (%)<Input type="number" min="0.01" max="0.5" step="0.01" value={slippage} disabled={busy} onChange={e => setSlippage(e.target.value)} /></Field>
    <Field>Maximum signed transactions per 24 hours<Input type="number" min="2" max="1000" step="1" value={transactions} disabled={busy} onChange={e => setTransactions(e.target.value)} /></Field>
    <label><input type="checkbox" checked={accepted} disabled={busy} onChange={e => setAccepted(e.target.checked)} /> I authorize the server to hold this wallet key and execute swaps while I am offline. A compromised signer host could transfer my funds.</label>
    <Note>The key is encrypted before upload and stored only by the isolated signer. Never enter a recovery phrase. Changing limits does not reset past spending. Lower transaction limits can delay exits until allowance renews.</Note>
    <Button disabled={busy || !valid || !accepted} onClick={() => void save()}>{busy ? "Waiting for wallet approval…" : limits ? "Approve updated limits in Phantom" : "Register wallet with Phantom approval"}</Button>
    {message && <p role="status">{message}</p>}
  </Card>;
}
