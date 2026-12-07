export type PricePoint = { at: string; price: string | null };
export type Snapshot = {
  priceUsd: string;
  liquidityUsd: number | null;
  volume24h: number | null;
  change24h: number | null;
  observedAt: string;
  flow: Record<string, { buys: number | null; sells: number | null }> | null;
};
export type MarketFeed = {
  status: string;
  history?: PricePoint[];
  snapshot: Snapshot | null;
  pool: string;
  maxAgeSeconds: number;
  lastAttempt: string | null;
};

export type Sample = { time: number; value: number | null };

// A reconnect can supply the same observation in both the archive and the stream.
export function chartSamples(
  history: PricePoint[],
  latest?: PricePoint,
  initial?: PricePoint,
) {
  const values = new Map<number, number | null>();
  for (const p of [initial, ...history, latest]) {
    if (!p) continue;
    const time = Date.parse(p.at);
    const value = p.price == null || !p.price.trim() ? null : Number(p.price);
    if (Number.isFinite(time) && (value === null || Number.isFinite(value)))
      values.set(time, value);
  }
  return Array.from(values, ([time, value]) => ({ time, value })).sort(
    (a, b) => a.time - b.time,
  );
}

// Older samples remain available in the server archive after this live window rolls over.
export function appendObservation(
  points: PricePoint[],
  at: string,
  price: string | null,
) {
  const previous = points.at(-1);
  const time = Date.parse(at);
  if (!Number.isFinite(time) || (previous && time < Date.parse(previous.at)))
    return points;
  if (previous && time === Date.parse(previous.at)) {
    if (price === previous.price) return points;
    return [...points.slice(0, -1), { at, price }];
  }
  return [...points.slice(-599), { at, price }];
}
