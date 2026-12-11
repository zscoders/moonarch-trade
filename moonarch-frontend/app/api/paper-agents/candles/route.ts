import { backendFetch, base } from "../../backend";

type Candle = {
  time: number;
  open: number;
  high: number;
  low: number;
  close: number;
};
const solanaKey = /^[1-9A-HJ-NP-Za-km-z]{32,44}$/;
const noStore = { "Cache-Control": "private, no-store" };

let providerRetryAt = 0;

async function marketCandles(pool: string, mint: string) {
  if (Date.now() < providerRetryAt) return [];
  const url = new URL(
    `https://api.geckoterminal.com/api/v2/networks/solana/pools/${pool}/ohlcv/minute`,
  );
  url.search = new URLSearchParams({
    aggregate: "1",
    limit: "120",
    currency: "usd",
    token: mint,
  }).toString();
  const response = await fetch(url, {
    next: { revalidate: 30 },
    signal: AbortSignal.timeout(4500),
  });
  if (response.status === 429) {
    const seconds = Number(response.headers.get("retry-after"));
    providerRetryAt =
      Date.now() +
      1000 *
        (Number.isFinite(seconds) && seconds > 0 ? Math.min(seconds, 600) : 60);
    return [];
  }
  if (!response.ok) return [];
  const body = await response.json();
  const rows: unknown = body.data?.attributes?.ohlcv_list;
  if (!Array.isArray(rows)) return [];
  const unique = new Map<number, Candle>();
  for (const row of rows) {
    if (!Array.isArray(row) || row.length < 5) continue;
    const [time, open, high, low, close] = row;
    if (
      !Number.isSafeInteger(time) ||
      time <= 0 ||
      time % 60 ||
      ![open, high, low, close].every((v) => Number.isFinite(v) && v > 0)
    )
      continue;
    if (high < Math.max(open, close) || low > Math.min(open, close)) continue;
    unique.set(time, { time, open, high, low, close });
  }
  return [...unique.values()].sort((a, b) => a.time - b.time);
}

export async function GET(req: Request) {
  const params = new URL(req.url).searchParams;
  const mint = params.get("mint") ?? "";
  const pool = params.get("pool") ?? "";
  if (!solanaKey.test(mint) || !solanaKey.test(pool))
    return new Response(null, { status: 400 });
  try {
    const auth = await backendFetch(new URL("/v1/auth/session", base()), {
      cache: "no-store",
      signal: AbortSignal.timeout(3000),
    });
    if (!auth.ok) return new Response(null, { status: auth.status });
    const account = await auth.json();
    if (!account.authenticated || !account.operator)
      return new Response(null, { status: account.authenticated ? 403 : 401 });
    const bars = await marketCandles(pool, mint).catch(() => []);
    if (bars.length)
      return Response.json({ source: "market", bars }, { headers: noStore });
    const target = new URL("/v1/paper-agents/quotes", base());
    target.search = new URLSearchParams({ mint, pool }).toString();
    const quotes = await backendFetch(target, {
      cache: "no-store",
      signal: AbortSignal.timeout(4000),
    });
    if (!quotes.ok) throw Error();
    const byMinute = new Map<number, Candle>();
    for (const point of (await quotes.json()) as {
      time: number;
      price: number;
    }[]) {
      const minute = Math.floor(point.time / 60) * 60;
      const bar = byMinute.get(minute);
      if (!bar)
        byMinute.set(minute, {
          time: minute,
          open: point.price,
          high: point.price,
          low: point.price,
          close: point.price,
        });
      else {
        bar.close = point.price;
        bar.high = Math.max(bar.high, point.price);
        bar.low = Math.min(bar.low, point.price);
      }
    }
    return Response.json(
      { source: "quotes", bars: [...byMinute.values()] },
      { headers: noStore },
    );
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json(
      { code: "CANDLES_UNAVAILABLE" },
      { status: 503, headers: noStore },
    );
  }
}
