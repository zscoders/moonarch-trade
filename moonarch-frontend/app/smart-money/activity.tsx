"use client";

import { useEffect, useState } from "react";
import { Badge, Button, Card, CardHeader, Empty, Metric, Note } from "../ui/components";
import { Skeleton } from "../ui/skeleton";

type Observation = {
  wallet: string; pool: string; symbol: string; screen: string; slot: string;
  buy: boolean; swaps: number; cycles: number; wins: number; qualified: boolean;
};
type Activity = { through: string; screens: number; wallets: number; rows: Observation[] };
const compactKey = (key: string) => key.slice(0, 5) + "…" + key.slice(-5);

export function SmartMoney() {
  const [data, setData] = useState<Activity | null>(null);
  const [error, setError] = useState(false);
  const [revision, refresh] = useState(0);
  const [limit, setLimit] = useState(20);
  useEffect(() => {
    const abort = new AbortController();
    async function load() {
      try {
        const res = await fetch("/api/wallet-activity", { cache: "no-store", signal: abort.signal });
        if (!res.ok) throw Error();
        const next: Activity = await res.json();
        if (!abort.signal.aborted) { setData(next); setError(false); setLimit(20); }
      } catch {
        if (!abort.signal.aborted) setError(true);
      }
    }
    void load();
    return () => abort.abort();
  }, [revision]);
  return (
    <>
      <div className="grid g3">
        <Metric loading={!data && !error} label="Observed wallets" value={data?.wallets ?? "—"} note="Distinct measured swap authorities" />
        <Metric loading={!data && !error} label="Qualified buys" value={data?.rows.filter(row => row.qualified).length ?? "—"} note="Latest unique swap per wallet and pool" />
        <Metric loading={!data && !error} label="Screens sampled" value={data?.screens ?? "—"} note={data?.screens ? "Through #" + data.through : "Recent market archive"} />
      </div>
      <Card className="stack">
        <CardHeader title="Wallet activity"><Button onClick={() => refresh(n => n + 1)}>Refresh activity</Button></CardHeader>
        <Note>Measured PumpSwap trades across the latest 256 screens. A buy qualifies with at least three prior matched cycles and 75% gross wins in the same pool.</Note>
        {error && <p className="error" role="alert">Wallet activity is unavailable. Refresh to retry.</p>}
        {!data ? !error && <Skeleton variant="table" label="Loading wallet activity" /> : !data.rows.length
          ? <Empty>No attributable swaps in this sample.</Empty>
          : <div className="tablewrap"><table>
              <thead><tr>{["Wallet", "Pool", "Screen", "Last swap", "Swaps", "Prior cycles", "Gross wins", "Buyer"].map(label => <th key={label}>{label}</th>)}</tr></thead>
              <tbody>{data.rows.slice(0,limit).map(row => <tr key={row.pool + row.wallet}>
                <td title={row.wallet}>{compactKey(row.wallet)}</td>
                <td title={row.pool}>{row.symbol || compactKey(row.pool)}</td>
                <td title={"Finalized slot " + row.slot}>#{row.screen}</td><td>{row.buy ? "BUY" : "SELL"}</td>
                <td>{row.swaps}</td><td>{row.cycles}</td><td>{row.cycles ? row.wins + "/" + row.cycles : "—"}</td>
                <td><Badge tone={row.qualified ? "good" : ""}>{row.qualified ? "Qualified" : "Observed"}</Badge></td>
              </tr>)}</tbody>
            </table></div>}
        {data && limit < data.rows.length && <Button onClick={() => setLimit(n => n + 20)}>More wallets</Button>}
      </Card>
    </>
  );
}
