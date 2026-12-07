import { Suspense } from "react";
import Terminal from "./auto-trade/terminal";
import { menus, type Menu } from "./navigation";

const labels = new Map<Menu, string>();
for (const [, items] of menus) {
  for (const [, label, menu] of items) {
    if (menu) labels.set(menu, label);
  }
}

export function workspacePage(menu: Menu) {
  const label = labels.get(menu)!;
  function Page() {
    return (
      <Suspense fallback={<main className="loading">Loading workspace…</main>}>
        <Terminal menu={menu} label={label} />
      </Suspense>
    );
  }
  return { Page, metadata: { title: label + " · moonarch.trade" } };
}
