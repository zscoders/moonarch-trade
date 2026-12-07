"use client";
import Link from "next/link";
import { useEffect, useRef, type ReactNode } from "react";
import { menus, menuHref, type Mode, type Menu } from "../navigation";
import { Button, ButtonLink, Select } from "./components";
import { Icon } from "./icons";

function Brand({ mode, onClick }: { mode: Mode; onClick?: () => void }) {
  return (
    <Link
      href={menuHref("auto-trade", mode)}
      onClick={onClick}
      className="brand"
      aria-label="moonarch.trade"
    >
      <span className="brand-art" aria-hidden="true" />
    </Link>
  );
}

function Navigation({
  menu,
  mode,
  close,
}: {
  menu: Menu;
  mode: Mode;
  close?: () => void;
}) {
  return (
    <nav aria-label="Workspace navigation">
      {menus.map(([section, items]) => (
        <div className="nav-group" key={section}>
          <div className="nav-caption">{section}</div>
          {items.map(([icon, name, target]) =>
            target ? (
              <Link
                key={target}
                href={menuHref(target, mode)}
                aria-current={target === menu ? "page" : undefined}
                onClick={close}
              >
                <Icon name={icon} />
                {name}
              </Link>
            ) : (
              <Button
                key={name}
                disabled
                title={name + " is planned for a later phase"}
              >
                <Icon name={icon} />
                {name}
              </Button>
            ),
          )}
        </div>
      ))}
    </nav>
  );
}

type Props = {
  menu: Menu;
  mode: Mode;
  label: string;
  online: string;
  select: (mode: Mode) => void;
  children: ReactNode;
};
export function WorkspaceShell({
  menu,
  mode,
  label,
  online,
  select,
  children,
}: Props) {
  const drawer = useRef<HTMLDialogElement>(null);
  const close = () => drawer.current?.close();
  useEffect(() => {
    const mobile = window.matchMedia("(max-width: 760px)");
    const resize = () => {
      if (!mobile.matches) drawer.current?.close();
    };
    mobile.addEventListener("change", resize);
    return () => mobile.removeEventListener("change", resize);
  }, []);
  const status = (
    <div className="sidefoot">
      <span className={"dot " + (online === "Terminal online" ? "" : "idle")} />
      {online}
    </div>
  );
  return (
    <>
      <a className="skip-link" href="#workspace-content">
        Skip to content
      </a>
      <aside className="sidebar">
        <Brand mode={mode} />
        <Navigation menu={menu} mode={mode} />
        {status}
      </aside>
      <dialog
        ref={drawer}
        className="nav-drawer"
        id="workspace-menu"
        aria-label="Workspace menu"
        onClick={(e) => {
          if (e.target === e.currentTarget) close();
        }}
      >
        <div className="drawer-body">
          <div className="drawer-head">
            <Brand mode={mode} onClick={close} />
            <Button onClick={close} aria-label="Close navigation">
              <Icon name="close" />
            </Button>
          </div>
          <Navigation menu={menu} mode={mode} close={close} />
          {status}
        </div>
      </dialog>
      <main id="top">
        <header className="topbar">
          <div className="mobile-brand">
            <Button
              aria-label="Open navigation"
              aria-haspopup="dialog"
              aria-controls="workspace-menu"
              onClick={() => drawer.current?.showModal()}
            >
              <Icon name="menu" />
            </Button>
            <Brand mode={mode} />
          </div>
          <div className="crumb">
            Workspace <Icon name="chevron" size={12} /> <strong>{label}</strong>
          </div>
          <div className="actions">
            <span className="network">
              <Icon name="network" size={14} />
              Solana
            </span>
            <Select
              aria-label="Trading workspace"
              value={mode}
              onChange={(e) => select(e.target.value as Mode)}
            >
              <option value="PAPER">Paper mode</option>
              <option value="SHADOW">Live Market</option>
            </Select>
            <ButtonLink
              href={menuHref("wallet", mode)}
              aria-label="Phantom / Wallet"
            >
              <Icon name="wallet" size={16} />
              <span>Wallet</span>
            </ButtonLink>
          </div>
        </header>
        <div className="workspace-content" id="workspace-content" tabIndex={-1}>
          {children}
        </div>
        <footer className="footer">
          <span>moonarch.trade</span>
          <span>
            Solana mainnet ·{" "}
            {mode === "PAPER" ? "Virtual capital" : "Read only"} · Signing
            locked
          </span>
        </footer>
      </main>
    </>
  );
}
