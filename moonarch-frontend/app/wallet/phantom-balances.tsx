"use client";

import { useEffect, useState } from "react";
import type { Mode } from "../navigation";
import { Badge, Button, Card, CardHeader, Note } from "../ui/components";

type Holding = {
  mint: string;
  symbol: string;
  balanceRaw: string;
  decimals: number;
  usdValue: number | null;
};
type Balances = {
  address: string;
  page: number;
  hasMore: boolean;
  holdings: Holding[];
  pricedUsd: number | null;
  readAt: string;
};
const dollars = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });
function usd(value: number | null) {
  if (value === null) return "—";
  return value > 0 && value < 0.01 ? "<$0.01" : dollars.format(value);
}
function quantity({ balanceRaw, decimals }: Holding) {
  const digits = balanceRaw.padStart(decimals + 1, "0");
  if (!decimals) return digits;
  const fraction = digits.slice(-decimals).replace(/0+$/, "");
  return digits.slice(0, -decimals) + (fraction ? "." + fraction : "");
}
type Props = { mode: Mode; address: string };
export function PhantomBalances(props: Props) {
  const [page, setPage] = useState(1);
  const [revision, refresh] = useState(0);
  return (
    <Card className="stack">
      <CardHeader title="Phantom balance"><Badge>SOLANA MAINNET</Badge></CardHeader>
      <BalancePage key={page + "-" + revision} {...props} page={page}
        changePage={setPage} reload={() => refresh(n => n + 1)} />
    </Card>
  );
}
function BalancePage({ mode, address, page, changePage, reload }: Props & {
  page: number; changePage: (n: number) => void; reload: () => void;
}) {
  const [data, setData] = useState<Balances | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    async function read() {
      try {
        const res = await fetch(`/api/wallet?view=balances&mode=${mode}&page=${page}`, {
          cache: "no-store", signal: controller.signal,
        });
        if (res.status === 401) throw Error("Wallet session expired. Connect Phantom again.");
        if (!res.ok) throw Error("Mainnet balances are unavailable. Refresh to retry.");
        const result: Balances = await res.json();
        if (result.address !== address || result.page !== page) throw Error("Wallet session changed. Reconnect to view balances.");
        if (!controller.signal.aborted) setData(result);
      } catch (err) {
        if (!controller.signal.aborted) setError(err instanceof Error ? err.message : "Could not read balances.");
      }
    }
    void read();
    return () => controller.abort();
  }, [address, mode, page]);
  if (error) return <><p role="alert" className="notice">{error}</p><Button onClick={reload}>Refresh balance</Button></>;
  if (!data) return <Note role="status">Reading mainnet balances…</Note>;
  const paged = page > 1 || data.hasMore;
  return (
    <>
      <dl className="kv">
        <dt>{paged ? "Priced assets on this page" : "Estimated value of priced assets"}</dt>
        <dd>{usd(data.pricedUsd)}</dd>
      </dl>
      {data.holdings.length > 0 ? (
        <div className="tablewrap">
          <table>
            <thead><tr><th>Asset</th><th>Balance</th><th>Estimated USD</th></tr></thead>
            <tbody>{data.holdings.map(h => (
              <tr key={h.mint}>
                <td title={h.mint}>{h.symbol || h.mint.slice(0, 6) + "…" + h.mint.slice(-4)}</td>
                <td>{quantity(h)}</td>
                <td>{h.usdValue === null ? "Price unavailable" : usd(h.usdValue)}</td>
              </tr>
            ))}</tbody>
          </table>
        </div>
      ) : <Note>{page === 1 ? "No Solana balances found." : "No assets on this page."}</Note>}
      <Note>Checked {new Date(data.readAt).toLocaleTimeString()}{paged && ` · Page ${page}`}</Note>
      <div className="actions">
        <Button onClick={reload}>Refresh balance</Button>
        {page > 1 && <Button onClick={() => changePage(page - 1)}>Previous assets</Button>}
        {data.hasMore && <Button onClick={() => changePage(page + 1)}>More assets</Button>}
      </div>
    </>
  );
}
