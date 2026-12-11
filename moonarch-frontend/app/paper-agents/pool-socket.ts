import type { Swap } from "./swap-candles";
import type { Token } from "./use-agent-stream";

export type SwapState =
  | "connecting"
  | "subscribed"
  | "awaiting_usd"
  | "disconnected"
  | "unsupported"
  | "rpc_denied";

export function subscribePool(
  token: Pick<Token, "pool" | "mint">,
  onSwap: (swap: Swap) => void,
  onState: (state: SwapState) => void,
  onResume: () => void,
) {
  let closed = false;
  let permanent = false;
  let retry = 500;
  let subscribedBefore = false;
  let socket: WebSocket;
  let timer: ReturnType<typeof setTimeout>;
  let watchdog: ReturnType<typeof setTimeout>;
  function connect() {
    const url = new URL("/api/paper-agents/swaps", location.href);
    url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
    url.search = new URLSearchParams({
      pool: token.pool,
      mint: token.mint,
    }).toString();
    socket = new WebSocket(url);
    let firstAck = true;
    const arm = () => {
      clearTimeout(watchdog);
      watchdog = setTimeout(() => socket.close(), 35000);
    };
    arm();
    socket.onmessage = (event) => {
      if (closed) return;
      try {
        const msg = JSON.parse(event.data);
        arm();
        if (
          msg.type === "swap" &&
          msg.pool === token.pool &&
          msg.mint === token.mint &&
          msg.swap
        ) {
          onSwap(msg.swap);
        } else if (
          msg.type === "status" &&
          [
            "connecting",
            "subscribed",
            "awaiting_usd",
            "unsupported",
            "disconnected",
            "rpc_denied",
          ].includes(msg.state)
        ) {
          onState(msg.state);
          permanent = msg.state === "unsupported" || msg.state === "rpc_denied";
          if (msg.state === "subscribed" && firstAck) {
            if (subscribedBefore) onResume();
            firstAck = false;
            subscribedBefore = true;
            retry = 500;
          }
        }
      } catch {
        socket.close();
      }
    };
    socket.onclose = () => {
      clearTimeout(watchdog);
      if (closed || permanent) return;
      onState("disconnected");
      timer = setTimeout(connect, retry);
      retry = Math.min(15000, retry * 2);
    };
  }
  connect();
  return () => {
    closed = true;
    clearTimeout(timer);
    clearTimeout(watchdog);
    socket.onclose = null;
    socket.close();
  };
}
