"use client";
import { useEffect, useRef, useState } from "react";
import { Button } from "./components";
import { Icon } from "./icons";

export function AccountMenu() {
  const details = useRef<HTMLDetailsElement>(null);
  const [email, setEmail] = useState("");
  useEffect(() => {
    let pending: AbortController | undefined;
    async function readSession() {
      if (document.visibilityState === "hidden") return;
      pending?.abort();
      const controller = new AbortController();
      pending = controller;
      try {
        const response = await fetch("/api/auth/session", { cache: "no-store", signal: controller.signal });
        const session = response.ok ? await response.json() : null;
        if (!controller.signal.aborted) {
          setEmail(session?.authenticated === true && typeof session.email === "string" ? session.email : "");
        }
      } catch {
        if (!controller.signal.aborted) setEmail("");
      }
    }
    void readSession();
    document.addEventListener("visibilitychange", readSession);
    return () => {
      document.removeEventListener("visibilitychange", readSession);
      pending?.abort();
    };
  }, []);

  useEffect(() => {
    function dismissOutside(event: PointerEvent) {
      const menu = details.current;
      if (menu?.open && event.target instanceof Node && !menu.contains(event.target)) menu.open = false;
    }
    function dismissOnEscape(event: KeyboardEvent) {
      const menu = details.current;
      if (event.key === "Escape" && menu?.open) {
        menu.open = false;
        menu.querySelector("summary")?.focus();
      }
    }
    document.addEventListener("pointerdown", dismissOutside);
    document.addEventListener("keydown", dismissOnEscape);
    return () => {
      document.removeEventListener("pointerdown", dismissOutside);
      document.removeEventListener("keydown", dismissOnEscape);
    };
  }, []);

  return (
    <details
      className="operator-account"
      ref={details}
      onBlur={(event) => {
        if (event.relatedTarget && !event.currentTarget.contains(event.relatedTarget)) {
          event.currentTarget.open = false;
        }
      }}
    >
      <summary className="btn account-trigger" aria-label={email ? "Account: " + email : "Account"}>
        <Icon name="user" size={16} />
        {email && <span className="operator-email">{email}</span>}
      </summary>
      <div className="account-panel">
        {email && <div className="account-address">{email}</div>}
        <form action="/api/auth/logout" method="post">
          <Button type="submit"><Icon name="logout" size={16} />Sign out</Button>
        </form>
      </div>
    </details>
  );
}
