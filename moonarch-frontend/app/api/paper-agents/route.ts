import { backendFetch, base } from "../backend";

export async function GET() {
  try {
    const r = await backendFetch(new URL("/v1/paper-agents", base()), {
      cache: "no-store", signal: AbortSignal.timeout(5000),
    });
    return new Response(r.body, { status: r.status, headers: {
      "Content-Type": "application/json", "Cache-Control": "no-store",
    } });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "AGENTS_UNAVAILABLE" }, { status: 503 });
  }
}
