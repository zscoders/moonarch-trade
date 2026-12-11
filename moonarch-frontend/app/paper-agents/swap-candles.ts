import type { UTCTimestamp } from "lightweight-charts";

export type Candle = {
  time: UTCTimestamp;
  open: number;
  high: number;
  low: number;
  close: number;
};
export type Prices = { source: "market" | "quotes"; bars: Candle[] };
export type Swap = { id: string; at: number; slot: number; price: number };

type LiveBar = { candle: Candle; firstSlot: number; lastSlot: number };

// History may arrive after swaps or be temporarily unavailable. Only USD bars
// can share an axis with USD swaps. Jupiter quotes use a separate USDC series.
export class SwapCandles {
  private history: Prices = { source: "market", bars: [] };
  private live = new Map<number, LiveBar>();
  private seen = new Set<string>();

  get source() {
    return this.live.size ? "market" : this.history.source;
  }
  get hasMarketHistory() {
    return this.history.source === "market" && this.history.bars.length > 0;
  }

  replaceHistory(history: Prices) {
    if (!history.bars.length && this.history.bars.length) return;
    if (history.source === "quotes" && this.hasMarketHistory) return;
    this.history = history;
    // A subsequent market bar confirms the previous historical minute is closed.
    const latest = history.bars.at(-1);
    if (history.source === "market" && latest) {
      for (const bar of history.bars)
        if (bar.time < latest.time) this.live.delete(bar.time);
    }
  }

  add(swap: Swap): Candle | null {
    if (
      !swap.id ||
      !Number.isSafeInteger(swap.at) ||
      swap.at <= 0 ||
      !Number.isSafeInteger(swap.slot) ||
      swap.slot <= 0 ||
      !Number.isFinite(swap.price) ||
      swap.price <= 0 ||
      this.seen.has(swap.id)
    )
      return null;
    this.seen.add(swap.id);
    if (this.seen.size > 16384)
      this.seen.delete(this.seen.values().next().value!);
    const time = (Math.floor(swap.at / 60) * 60) as UTCTimestamp;
    const latestHistory = this.history.bars.at(-1);
    if (
      this.hasMarketHistory &&
      latestHistory &&
      time < latestHistory.time &&
      this.history.bars.some((b) => b.time === time)
    )
      return null;
    const previous = this.live.get(time);
    if (previous) {
      const bar = previous.candle;
      bar.high = Math.max(bar.high, swap.price);
      bar.low = Math.min(bar.low, swap.price);
      if (swap.slot < previous.firstSlot) {
        bar.open = swap.price;
        previous.firstSlot = swap.slot;
      }
      if (swap.slot >= previous.lastSlot) {
        bar.close = swap.price;
        previous.lastSlot = swap.slot;
      }
    } else {
      this.live.set(time, {
        candle: {
          time,
          open: swap.price,
          high: swap.price,
          low: swap.price,
          close: swap.price,
        },
        firstSlot: swap.slot,
        lastSlot: swap.slot,
      });
      if (this.live.size > 120) this.live.delete(Math.min(...this.live.keys()));
    }
    const tick = this.live.get(time);
    return tick ? this.mergeBar(tick.candle) : null;
  }

  private mergeBar(live: Candle) {
    const history =
      this.history.source === "market"
        ? this.history.bars.find((b) => b.time === live.time)
        : undefined;
    return history
      ? {
          ...live,
          open: history.open,
          high: Math.max(history.high, live.high),
          low: Math.min(history.low, live.low),
        }
      : { ...live };
  }

  bars() {
    const bars = new Map<number, Candle>();
    if (this.source === this.history.source)
      for (const bar of this.history.bars) bars.set(bar.time, bar);
    for (const { candle } of this.live.values())
      bars.set(candle.time, this.mergeBar(candle));
    return [...bars.values()].sort((a, b) => a.time - b.time);
  }
}
