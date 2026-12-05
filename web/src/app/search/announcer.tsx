"use client";
import {
  createContext,
  type ReactNode,
  useContext,
  useEffect,
  useState,
} from "react";

// One status region for the whole search page, mounted outside the results'
// Suspense boundary so it survives each search (006 R8). Screen readers only
// announce a live region whose text changes after it mounted; a region
// mounted with each new result would never be heard.
const Ctx = createContext<(text: string) => void>(() => {});

export function Announcer({ children }: { children: ReactNode }) {
  const [text, setText] = useState("");
  return (
    <Ctx.Provider value={setText}>
      {children}
      <div
        role="status"
        aria-live="polite"
        className="sr-only"
        data-testid="search-announcer"
      >
        {text}
      </div>
    </Ctx.Provider>
  );
}

/** Announces `text` whenever it changes (a new search, a filter, Load more). */
export function Announce({ text }: { text: string }) {
  const announce = useContext(Ctx);
  useEffect(() => announce(text), [announce, text]);
  return null;
}
