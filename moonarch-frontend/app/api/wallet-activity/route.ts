import { backendFetch, base } from "../backend";

export async function GET() {
  try {
    const result = await backendFetch(new URL("/v1/wallet-activity", base()), {
      cache: "no-store",
      signal: AbortSignal.timeout(4500),
    });
    return new Response(result.body, {
      status: result.status,
      headers: {"Content-Type": "application/json", "Cache-Control": "no-store"},
    });
  } catch (error) {
    if (error instanceof Response) return error;
    return Response.json({ code: "WALLET_ACTIVITY_UNAVAILABLE" }, { status: 503 });
  }
}
