import { Suspense } from "react";
import { redirect } from "next/navigation";
import { backendFetch, base } from "../api/backend";
import { Skeleton } from "../ui/skeleton";

export const metadata = { title: "Sign in · moonarch.trade" };

const messages: Record<string, string> = {
  cancelled: "Google sign-in was cancelled. You can try again.",
  denied: "A verified Google email is required.",
  expired: "Your sign-in request expired. Start again to continue.",
  failed: "Google sign-in could not be verified. Please try again.",
  unavailable: "The sign-in service is unavailable. Please try again shortly.",
};

async function SignIn({ searchParams }: PageProps<"/login">) {
  const query = await searchParams;
  let status: { configured: boolean; authenticated: boolean; operator?: boolean; loginURL?: string } | undefined;
  try {
    const response = await backendFetch(new URL("/v1/auth/session", base()), {
      cache: "no-store", signal: AbortSignal.timeout(3000),
    });
    if (response.ok) status = await response.json();
  } catch {
    // The workspace stays locked while the API is offline.
  }
  if (status?.authenticated) redirect(status.operator ? "/auto-trade" : "/wallet");
  const login = status?.configured && status.loginURL ? new URL(status.loginURL) : null;
  if (login && typeof query.next === "string") login.searchParams.set("next", query.next);
  let message = typeof query.error === "string" && Object.hasOwn(messages, query.error) ? messages[query.error] : "";
  if (!status) message = messages.unavailable;
  else if (!status.configured) message = "Google sign-in has not been configured yet.";
  return (
    <>
      {login ? <a className="btn google-login" href={login.href} aria-label="Sign in with Google" /> :
        <button type="button" className="btn google-login" disabled aria-label="Sign in with Google" />}
      {message && <p role="status" className="login-status">{message}</p>}
    </>
  );
}

export default function Login(props: PageProps<"/login">) {
  return (
    <main className="login-page">
      <section className="login-card" aria-labelledby="login-title">
        <span className="brand-art" role="img" aria-label="moonarch.trade" />
        <h1 id="login-title">Sign in or register</h1>
        <p>Continue with Google to create an account or sign in.</p>
        <Suspense fallback={<Skeleton variant="button" label="Checking sign-in" />}>
          <SignIn {...props} />
        </Suspense>
      </section>
    </main>
  );
}
