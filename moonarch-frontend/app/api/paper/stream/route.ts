import { operatorToken, base, capability, selected } from "../../backend";
export async function GET(req: Request) {
  const p = new URL(req.url).searchParams,
    id = p.get("sessionId");
  try {
    if (!id || !(await selected(p.get("mode"), id)))
      return new Response(null, { status: 403 });
    const key = await capability();
    if (!key) return new Response(null, { status: 503 });
    const url = new URL("/v1/ws", base());
    url.protocol = url.protocol === "https:" ? "wss:" : "ws:";
    url.searchParams.set("sessionId", id);
    if (p.get("market") === "1") url.searchParams.set("market", "1");
    if (p.get("scanner") === "1") url.searchParams.set("scanner", "1");
    if (p.get("compact") === "1") url.searchParams.set("compact", "1");
    const socket = new WebSocket(url, ["moonarch.v1", "auth." + key, "session." + await operatorToken()]);
    let ended = false;
    const encoder = new TextEncoder();
    const stream = new ReadableStream<Uint8Array>({
      start(ctrl) {
        function end() {
          if (ended) return;
          ended = true;
          req.signal.removeEventListener("abort", end);
          socket.close();
          ctrl.close();
        }
        req.signal.addEventListener("abort", end, { once: true });
        socket.onclose = end;
        socket.onerror = end;
        socket.onmessage = (ev) => {
          if (ended) return;
          if ((ctrl.desiredSize ?? 0) < 0) {
            end();
            return;
          }
          ctrl.enqueue(encoder.encode("data: " + ev.data + "\n\n"));
        };
        if (req.signal.aborted) end();
      },
      cancel() {
        ended = true;
        socket.close();
      },
    });
    return new Response(stream, {
      headers: {
        "Content-Type": "text/event-stream",
        "Cache-Control": "no-store, no-transform",
        "X-Accel-Buffering": "no",
      },
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return new Response(null, { status: 503 });
  }
}
