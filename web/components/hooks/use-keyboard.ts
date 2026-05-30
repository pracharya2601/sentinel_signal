"use client";

// Tier-2 keyboard shortcut hook.
//
// Listens for single-key shortcuts on document and routes them to the
// caller's handler map. Suppresses firing when the user is typing in
// an <input>, <textarea>, or contentEditable region so we never steal
// keystrokes from the chat composer or search box.
//
// Modifier keys (ctrl/meta/alt) suppress firing too — those belong to
// the browser / Tier-3 command palette.

import { useEffect } from "react";

type Handler = () => void;
type Map = Record<string, Handler | undefined>;

type Options = {
  enabled?: boolean;
};

function isTypingTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  const tag = target.tagName;
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") return true;
  if (target.isContentEditable) return true;
  return false;
}

export function useKeyboard(map: Map, { enabled = true }: Options = {}) {
  useEffect(() => {
    if (!enabled) return;

    function onKeyDown(e: KeyboardEvent) {
      if (e.ctrlKey || e.metaKey || e.altKey) return;
      if (isTypingTarget(e.target)) return;
      const key = e.key.toLowerCase();
      const handler = map[key];
      if (!handler) return;
      e.preventDefault();
      handler();
    }

    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
    // Re-bind whenever the handler identities change. Callers should
    // memoize if they care.
  }, [map, enabled]);
}
