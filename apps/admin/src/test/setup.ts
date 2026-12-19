import "@testing-library/jest-dom/vitest";
import { cleanup, configure } from "@testing-library/react";
import { afterEach } from "vitest";

// The full suite runs files in parallel; the default 1 s wait is too short for
// a loaded machine.
configure({ asyncUtilTimeout: 5000 });

afterEach(() => {
  cleanup();
  // The branch the user was last in is remembered here (`src/branch.tsx`).
  window.localStorage.clear();
});

// Ant Design's responsive hooks call matchMedia, and jsdom's own does not
// follow the window's width. This one answers `min-width` and `max-width`
// queries from `window.innerWidth`, which is 1440 for every test unless it
// sets another (the phone layout is below 576 px).
const desktopWidth = 1440;

function matches(query: string): boolean {
  const terms = [...query.matchAll(/\((min|max)-width:\s*([\d.]+)px\)/g)];
  // Any other query (motion, colour scheme, hover) does not match, as before.
  return (
    terms.length > 0 &&
    terms.every(([, kind, px]) =>
      kind === "min"
        ? window.innerWidth >= Number(px)
        : window.innerWidth <= Number(px),
    )
  );
}

window.matchMedia = (query: string): MediaQueryList => ({
  matches: matches(query),
  media: query,
  onchange: null,
  addEventListener: () => {},
  removeEventListener: () => {},
  addListener: () => {},
  removeListener: () => {},
  dispatchEvent: () => false,
});

window.innerWidth = desktopWidth;
afterEach(() => {
  window.innerWidth = desktopWidth;
});
