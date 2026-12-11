import assert from "node:assert/strict";
import { test } from "node:test";
import { SwapCandles } from "../app/paper-agents/swap-candles.ts";

const bar = (time, price) => ({
  time,
  open: price,
  high: price,
  low: price,
  close: price,
});
const swap = (id, at, slot, price) => ({ id, at, slot, price });

test("late history preserves live extremes and close; the next minute reconciles", () => {
  const model = new SwapCandles();
  const first = swap("first", 120, 41, 5);
  model.add(first);
  model.add(swap("next", 123, 42, 6));
  model.add(swap("late", 121, 40, 3));
  assert.equal(model.add(first), null);
  model.replaceHistory({ source: "market", bars: [bar(60, 2), bar(120, 4)] });
  assert.deepEqual(model.bars().at(-1), {
    time: 120,
    open: 4,
    high: 6,
    low: 3,
    close: 6,
  });
  model.add(swap("new", 180, 50, 7));
  model.replaceHistory({ source: "market", bars: [bar(120, 4), bar(180, 8)] });
  assert.equal(model.add(swap("replayed after reconnect", 127, 45, 99)), null);
  assert.deepEqual(model.bars(), [
    bar(120, 4),
    { time: 180, open: 8, high: 8, low: 7, close: 7 },
  ]);
});

test("quote fallback and live swaps keep independent units", () => {
  const model = new SwapCandles();
  model.replaceHistory({ source: "quotes", bars: [bar(60, 10)] });
  assert.equal(model.source, "quotes");
  model.add(swap("live", 180, 50, 7));
  assert.equal(model.source, "market");
  assert.deepEqual(model.bars(), [bar(180, 7)]);
  model.replaceHistory({ source: "market", bars: [bar(60, 2)] });
  model.replaceHistory({ source: "quotes", bars: [bar(120, 99)] });
  assert.deepEqual(model.bars(), [bar(60, 2), bar(180, 7)]);
});
