"use client";
import Link from "next/link";
import { memo, useCallback, useEffect, useId, useRef, useSyncExternalStore, type ReactNode } from "react";
import { menus, menuHref, type Mode, type Menu } from "../navigation";
import { Button, ButtonLink, Select } from "./components";
import { Icon } from "./icons";
import { AccountMenu } from "./account-menu";

const sidebarKey = "moonarch.sidebar.collapsed";
let unsavedSidebarCollapsed: boolean | undefined;
function readSidebarCollapsed() {
  if (unsavedSidebarCollapsed !== undefined) return unsavedSidebarCollapsed;
  try { return localStorage.getItem(sidebarKey) === "true"; }
  catch { return false; }
}
function toggleSidebar() {
  const collapsed = !readSidebarCollapsed();
  try {
    localStorage.setItem(sidebarKey, String(collapsed));
    unsavedSidebarCollapsed = undefined;
  } catch {
    unsavedSidebarCollapsed = collapsed;
  }
  window.dispatchEvent(new Event(sidebarKey));
}
function subscribeSidebar(notify: () => void) {
  window.addEventListener(sidebarKey, notify);
  window.addEventListener("storage", notify);
  return () => {
    window.removeEventListener(sidebarKey, notify);
    window.removeEventListener("storage", notify);
  };
}
const defaultSidebarCollapsed = () => false;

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

const Navigation = memo(function Navigation({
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
                aria-label={name}
                title={name}
                aria-current={target === menu ? "page" : undefined}
                onClick={close}
              >
                <Icon name={icon} />
                <span className="nav-label">{name}</span>
              </Link>
            ) : (
              <Button
                key={name}
                disabled
                aria-label={name}
                title={name + " is planned for a later phase"}
              >
                <Icon name={icon} />
                <span className="nav-label">{name}</span>
              </Button>
            ),
          )}
        </div>
      ))}
    </nav>
  );
});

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
  const sidebarId = useId();
  const drawerId = useId();
  const sidebarCollapsed = useSyncExternalStore(subscribeSidebar, readSidebarCollapsed, defaultSidebarCollapsed);
  const sidebarAction = sidebarCollapsed ? "Expand sidebar" : "Collapse sidebar";
  const drawer = useRef<HTMLDialogElement>(null);
  const close = useCallback(() => drawer.current?.close(), []);
  useEffect(() => {
    const mobile = window.matchMedia("(max-width: 760px)");
    const resize = () => {
      if (!mobile.matches) drawer.current?.close();
    };
    mobile.addEventListener("change", resize);
    return () => mobile.removeEventListener("change", resize);
  }, []);
  const status = (
    <div className="sidefoot" title={online}>
      <span className={"dot " + (online === "Terminal online" ? "" : "idle")} />
      <span className="sidefoot-label">{online}</span>
    </div>
  );
  return (
    <>
      <a className="skip-link" href="#workspace-content">
        Skip to content
      </a>
      <aside className="sidebar" id={sidebarId} data-collapsed={sidebarCollapsed}>
        <Brand mode={mode} />
        <Navigation menu={menu} mode={mode} />
        {status}
      </aside>
      <dialog
        ref={drawer}
        className="nav-drawer"
        id={drawerId}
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
              aria-controls={drawerId}
              onClick={() => drawer.current?.showModal()}
            >
              <Icon name="menu" />
            </Button>
            <Brand mode={mode} />
          </div>
          <div className="crumb">
            <Button
              className="sidebar-toggle"
              aria-controls={sidebarId}
              aria-expanded={!sidebarCollapsed}
              aria-label={sidebarAction}
              title={sidebarAction}
              onClick={toggleSidebar}
            >
              <Icon name="sidebar" />
            </Button>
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
            <AccountMenu />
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
