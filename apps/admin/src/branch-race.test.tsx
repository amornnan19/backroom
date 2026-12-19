import { render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import App from "./App";
import { resetSession } from "./providers/auth-provider";
import { branch, installFakeApi } from "./test/fake-api";

// The switch is driven outside act(), as a browser does: React may then
// render a navigation as an interruptible transition. `fireEvent` runs inside
// act(), which flushes a transition at once and hides the state in between,
// so this test dispatches native events. It fails when `BrowserRouter` loses
// `useTransitions={false}` (see App.tsx).
beforeEach(() => {
  resetSession();
  (
    globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
  ).IS_REACT_ACT_ENVIRONMENT = false;
  window.confirm = vi.fn(() => true);
});
afterEach(() => {
  (
    globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
  ).IS_REACT_ACT_ENVIRONMENT = true;
});

it("never shows Chiang Mai rows under Bangkok's name while Bangkok's reload is pending", async () => {
  const api = installFakeApi({ signedIn: true });
  window.history.pushState({}, "", "/b/BKK/stock");
  render(<App />);
  await screen.findByText("JE-SLIM-32");
  const release = api.hold(
    "GET /api/v1/stock-levels",
    (call) => call.headers.get("X-Branch-Id") === branch.bkk,
  );
  // A BKK reload that stays pending.
  screen
    .getByRole("columnheader", { name: "On hand" })
    .dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await new Promise((r) => setTimeout(r, 50));
  const leaks: string[] = [];
  const check = () => {
    const text = document.body.textContent ?? "";
    if (text.includes("Branch: BKK") && text.includes("BG-TOTE-ONE"))
      leaks.push(location.pathname);
  };
  const obs = new MutationObserver(check);
  obs.observe(document.body, {
    childList: true,
    subtree: true,
    characterData: true,
  });
  const select = document.querySelector(
    ".backroom-branch-select .ant-select-selector",
  )!;
  select.dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
  const option = await waitFor(() => {
    const o = document.querySelector(
      '.ant-select-item-option[title="CNX — Chiang Mai"]',
    );
    expect(o).not.toBeNull();
    return o!;
  });
  option.dispatchEvent(new MouseEvent("click", { bubbles: true }));
  await screen.findByText("Branch: CNX — Chiang Mai");
  await screen.findByText("BG-TOTE-ONE");
  await new Promise((r) => setTimeout(r, 200));
  obs.disconnect();
  release();
  expect(leaks).toEqual([]);
});
