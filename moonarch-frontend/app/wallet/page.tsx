import { Suspense } from "react";
import { redirect } from "next/navigation";
import { backendFetch, base } from "../api/backend";
import Terminal from "../auto-trade/terminal";
import Loading from "../loading";
import { AccountMenu } from "../ui/account-menu";
import { Wallet } from "./wallet";

export const metadata = { title: "Wallet · moonarch.trade" };

async function AccountWallet() {
  const response = await backendFetch(new URL("/v1/auth/session", base()), { cache: "no-store" });
  if (!response.ok) throw Error("Account unavailable");
  const account = await response.json();
  if (!account.authenticated) redirect("/login?next=/wallet");
  if (account.operator) return <Terminal menu="wallet" label="Wallet" />;
  return (
    <main className="account-wallet">
      <header><h1>My wallet</h1><AccountMenu /></header>
      <Wallet mode="PAPER" />
    </main>
  );
}

export default function Page() {
  return <Suspense fallback={<Loading />}><AccountWallet /></Suspense>;
}
