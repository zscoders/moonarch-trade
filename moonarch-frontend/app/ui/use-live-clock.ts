"use client";

import { useSyncExternalStore } from "react";

const listeners = new Set<() => void>();
let now = 0;
let timer: number | undefined;

function tick() {
  now = Date.now();
  for (const listener of listeners) listener();
}

function syncVisibility() {
  window.clearInterval(timer);
  if (!document.hidden) {
    tick();
    timer = window.setInterval(tick, 1000);
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  if (listeners.size === 1) {
    document.addEventListener("visibilitychange", syncVisibility);
    syncVisibility();
  }
  return () => {
    listeners.delete(listener);
    if (!listeners.size) {
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", syncVisibility);
    }
  };
}

const idle = () => () => {};

// Subscribe to a displayed value so a clock tick only renders it when it changes.
export function useLiveClock<T>(read: (time: number) => T, enabled = true) {
  return useSyncExternalStore(enabled ? subscribe : idle, () => read(enabled ? now : 0), () => read(0));
}
