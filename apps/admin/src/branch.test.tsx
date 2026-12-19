import { QueryClient } from "@tanstack/react-query";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import { getActiveBranch } from "./api/http";
import { storageKey } from "./branch";
import { resetSession } from "./providers/auth-provider";
import {
  apiError,
  bkk,
  branch,
  cnx,
  installFakeApi,
  prod,
  type Call,
} from "./test/fake-api";

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

function location() {
  return window.location.pathname + window.location.search;
}

const stockPath = /^\/api\/v1\/stock-levels(\?|$)/;
const stockCalls = (api: Api) =>
  api.calls.filter((call) => stockPath.test(call.path));
const meCalls = (api: Api) => api.called("GET /api/v1/auth/me");
const sentBranch = (call: Call) => call.headers.get("X-Branch-Id");

// The select of the header, and what it shows closed.
const switcher = () => screen.getByRole("combobox", { name: "Branch" });
const shown = () =>
  document.querySelector(".backroom-branch-select .ant-select-selection-item")
    ?.textContent;

// Opens the switcher and picks a branch. The popup takes a moment to open and
// its options do not exist before: the test waits for the one it wants.
async function choose(label: string) {
  fireEvent.mouseDown(switcher());
  const option = await waitFor(() => {
    const found = document.querySelector(
      `.ant-select-item-option[title="${label}"]`,
    );
    expect(found, `option ${label}`).not.toBeNull();
    return found!;
  });
  fireEvent.click(option);
}

async function openStock(path = "/b/BKK/stock") {
  renderAt(path);
  await screen.findByRole("heading", { name: "Stock" });
  await screen.findByText("TS-BASIC-M");
}

// The SKUs of the table, top to bottom.
function skus() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((row) => within(row).getAllByRole("cell")[0]!.textContent);
}

const searchBox = () =>
  screen.getByRole("textbox", { name: "Search by SKU or name" });

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

// Rows only Bangkok has, and the one only Chiang Mai has.
const bangkokOnly = ["JE-SLIM-32", "TS-BASIC-L"];
const chiangMaiOnly = ["BG-TOTE-ONE"];

// Records, after every change of the page, which of `skus` are on it while
// its heading names `heading`. Anything in the result was shown under the
// wrong branch's name.
function watchForLeaks(heading: string, skuList: string[]) {
  const leaks: string[] = [];
  const check = () => {
    const text = document.body.textContent ?? "";
    for (const sku of skuList) {
      if (text.includes(heading) && text.includes(sku)) {
        leaks.push(`${sku} under ${heading}`);
      }
    }
  };
  const observer = new MutationObserver(check);
  observer.observe(document.body, {
    childList: true,
    subtree: true,
    characterData: true,
  });
  return {
    leaks,
    stop() {
      check();
      observer.disconnect();
    },
  };
}

describe("the branch in the URL", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    vi.stubGlobal(
      "confirm",
      vi.fn(() => true),
    );
    window.confirm = vi.fn(() => true);
  });

  afterEach(() => {
    vi.restoreAllMocks();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("old addresses", () => {
    it.each([
      ["/", "/b/BKK"],
      ["/products?currentPage=2&pageSize=2", "/b/BKK/products"],
      ["/products/new", "/b/BKK/products/new"],
      [`/products/${prod.oxford}/edit`, `/b/BKK/products/${prod.oxford}/edit`],
      ["/categories", "/b/BKK/categories"],
      ["/suppliers?currentPage=1&pageSize=2", "/b/BKK/suppliers"],
    ])("%s goes to %s, keeping the query", async (from, to) => {
      renderAt(from);

      await waitFor(() => expect(window.location.pathname).toBe(to));
      const query = from.split("?")[1];
      if (query !== undefined) {
        expect(window.location.search).toContain(query);
      }
    });

    it("replaces the entry, so Back does not return to the old address", async () => {
      window.history.pushState({}, "", "/somewhere-before");
      const before = window.history.length;
      renderAt("/categories");

      await waitFor(() =>
        expect(window.location.pathname).toBe("/b/BKK/categories"),
      );
      expect(window.history.length).toBe(before + 1);
    });
  });

  describe("the default branch", () => {
    it("is the one last used, when the user still has it", async () => {
      window.localStorage.setItem(storageKey, "CNX");
      renderAt("/");

      await waitFor(() => expect(location()).toBe("/b/CNX"));
    });

    it("is the first by code when the stored one is not theirs", async () => {
      window.localStorage.setItem(storageKey, "HKT");
      api.state.branches = [cnx, bkk];
      renderAt("/");

      await waitFor(() => expect(location()).toBe("/b/BKK"));
    });

    it("is the first by code when nothing is stored, whatever the order the API gave", async () => {
      api.state.branches = [cnx, bkk];
      renderAt("/");

      await waitFor(() => expect(location()).toBe("/b/BKK"));
    });

    it("is written each time a branch page is shown", async () => {
      await openStock("/b/CNX/stock");

      expect(window.localStorage.getItem(storageKey)).toBe("CNX");
    });

    it("loses to the branch in a deep link", async () => {
      window.localStorage.setItem(storageKey, "CNX");
      await openStock("/b/BKK/stock");

      expect(location()).toMatch(/^\/b\/BKK\/stock/);
      expect(skus()).toEqual(["JE-SLIM-32", "TS-BASIC-L", "TS-BASIC-M"]);
      expect(window.localStorage.getItem(storageKey)).toBe("BKK");
    });

    it("is where the sider leads from a page that is in no branch", async () => {
      window.localStorage.setItem(storageKey, "CNX");
      renderAt("/profile");

      expect(
        await screen.findByRole("link", { name: "Products" }),
      ).toHaveAttribute("href", "/b/CNX/products");
    });
  });

  describe("the code in the URL", () => {
    it("is matched ignoring case, and replaced by the canonical one with the query kept", async () => {
      renderAt("/b/bkk/suppliers?currentPage=1&pageSize=2");

      await waitFor(() =>
        expect(window.location.pathname).toBe("/b/BKK/suppliers"),
      );
      expect(window.location.search).toContain("pageSize=2");
      await screen.findByRole("heading", { name: "Suppliers" });
    });

    it("that is not the user's shows their branches inside the shell, and sends nothing for it", async () => {
      renderAt("/b/HKT/stock?currentPage=1");

      expect(
        await screen.findByText("You do not have access to this branch."),
      ).toBeInTheDocument();
      expect(screen.getByText("Choose one of your branches:")).toBeVisible();
      expect(
        screen.getByRole("link", { name: "BKK — Bangkok" }),
      ).toHaveAttribute("href", "/b/BKK/stock");
      expect(
        screen.getByRole("link", { name: "CNX — Chiang Mai" }),
      ).toHaveAttribute("href", "/b/CNX/stock");
      // In the shell, and not redirected.
      expect(screen.getByRole("main")).toContainElement(
        screen.getByText("You do not have access to this branch."),
      );
      expect(location()).toBe("/b/HKT/stock?currentPage=1");
      await new Promise((resolve) => setTimeout(resolve, 100));
      expect(stockCalls(api)).toHaveLength(0);
      expect(api.calls.filter((call) => sentBranch(call) !== null)).toEqual([]);
      expect(window.localStorage.getItem(storageKey)).toBeNull();
    });

    it("that is not the user's does not fall back to the default branch", async () => {
      window.localStorage.setItem(storageKey, "CNX");
      renderAt("/b/HKT/stock");

      await screen.findByText("You do not have access to this branch.");
      expect(location()).toBe("/b/HKT/stock");
      expect(screen.queryByText("TS-BASIC-M")).not.toBeInTheDocument();
    });

    it("that is not the user's still has the switcher, which leads to the same page in their branch", async () => {
      renderAt("/b/HKT/stock");
      await screen.findByText("You do not have access to this branch.");

      await choose("CNX — Chiang Mai");

      await screen.findByText("BG-TOTE-ONE");
      expect(location()).toMatch(/^\/b\/CNX\/stock/);
    });

    it("of a user with no branch says so, on every branch path and on /", async () => {
      api.state.branches = [];
      for (const path of ["/b/BKK/stock", "/b/BKK", "/", "/products"]) {
        renderAt(path);
        expect(
          await screen.findByText("Your account is not assigned to a branch."),
        ).toBeInTheDocument();
        expect(
          screen.getByText("Ask an owner to add you to one."),
        ).toBeVisible();
        cleanup();
      }
      expect(api.calls.filter((call) => sentBranch(call) !== null)).toEqual([]);
    });

    it("of a user with no branch leaves Profile and sign-out working", async () => {
      api.state.branches = [];
      renderAt("/profile");

      expect(
        await screen.findByRole("heading", { name: "Profile" }),
      ).toBeInTheDocument();
      fireEvent.click(
        await screen.findByRole("button", { name: /Account menu/ }),
      );
      fireEvent.click(await screen.findByText("Sign out"));
      await screen.findByRole("button", { name: "Sign in" });
    });
  });

  describe("the header", () => {
    it("carries the branch's id on every request of a branch page", async () => {
      await openStock();
      fireEvent.click(screen.getByRole("link", { name: "Products" }));
      await screen.findByRole("heading", { name: "Products" });
      await screen.findByText("Oxford Shirt");

      const data = api.calls.filter((call) =>
        /^\/api\/v1\/(stock-levels|products|categories)/.test(call.path),
      );
      expect(data.some((call) => call.path.includes("/products"))).toBe(true);
      expect(data.some((call) => call.path.includes("/stock-levels"))).toBe(
        true,
      );
      expect(data.map(sentBranch)).toEqual(data.map(() => branch.bkk));
    });

    it("is the new branch's after switching, and never the old one's again", async () => {
      await openStock();
      const before = api.calls.length;

      await choose("CNX — Chiang Mai");
      await screen.findByText("BG-TOTE-ONE");

      const after = api.calls.slice(before);
      expect(stockCalls(api).at(-1)).toBeDefined();
      const stock = after.filter((call) => stockPath.test(call.path));
      expect(stock.length).toBeGreaterThan(0);
      expect(stock.map(sentBranch)).toEqual(stock.map(() => branch.cnx));
    });

    it("is on the first request even when every effect runs twice (StrictMode)", async () => {
      window.history.pushState({}, "", "/b/BKK/stock");
      render(
        <StrictMode>
          <App />
        </StrictMode>,
      );
      await screen.findByText("TS-BASIC-M");

      const stock = stockCalls(api);
      expect(stock.length).toBeGreaterThan(0);
      expect(stock.map(sentBranch)).toEqual(stock.map(() => branch.bkk));
      expect(
        screen.queryByText("Could not load stock."),
      ).not.toBeInTheDocument();
    });

    it("is not sent from the profile", async () => {
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      expect(api.calls.filter((call) => sentBranch(call) !== null)).toEqual([]);
    });
  });

  describe("the switcher", () => {
    it("is a select named Branch, showing the active branch with its name", async () => {
      await openStock();

      expect(shown()).toBe("BKK — Bangkok");
      fireEvent.mouseDown(switcher());
      await waitFor(() =>
        expect(
          document.querySelector(
            '.ant-select-item-option[title="CNX — Chiang Mai"]',
          ),
        ).not.toBeNull(),
      );
      expect(
        [...document.querySelectorAll(".ant-select-item-option")].map(
          (option) => option.getAttribute("title"),
        ),
      ).toEqual(["BKK — Bangkok", "CNX — Chiang Mai"]);
    });

    it("is plain text, not a select, for a user with one branch", async () => {
      api.state.branches = [bkk];
      await openStock();

      const header = within(screen.getByRole("banner"));
      expect(header.getByText("BKK — Bangkok")).toBeInTheDocument();
      expect(
        screen.queryByRole("combobox", { name: "Branch" }),
      ).not.toBeInTheDocument();
    });

    it("works from the keyboard", async () => {
      await openStock();

      switcher().focus();
      fireEvent.keyDown(switcher(), { key: "ArrowDown", keyCode: 40 });
      await waitFor(() =>
        expect(
          document.querySelector(
            '.ant-select-dropdown:not(.ant-select-dropdown-hidden) .ant-select-item-option[title="CNX — Chiang Mai"]',
          ),
        ).not.toBeNull(),
      );
      fireEvent.keyDown(switcher(), { key: "ArrowDown", keyCode: 40 });
      fireEvent.keyDown(switcher(), { key: "Enter", keyCode: 13 });

      await screen.findByText("BG-TOTE-ONE");
      expect(location()).toMatch(/^\/b\/CNX\/stock/);
    });

    it("shows the code alone on a phone, at least 40 px tall", async () => {
      window.innerWidth = 390;
      await openStock();

      expect(shown()).toBe("BKK");
      expect(document.querySelector(".backroom-branch-select")).toHaveClass(
        "ant-select-lg",
      );
    });

    it("from a page of one branch lands on the list of the same resource in the other, with no query", async () => {
      renderAt("/b/BKK/stock?currentPage=2&pageSize=2");
      await screen.findByText("TS-BASIC-M");

      await choose("CNX — Chiang Mai");

      await screen.findByText("BG-TOTE-ONE");
      expect(window.location.pathname).toBe("/b/CNX/stock");
      // The page of the other branch starts from its own defaults.
      expect(window.location.search).not.toContain("currentPage=2");
      expect(shown()).toBe("CNX — Chiang Mai");
    });

    it("from the dashboard lands on the dashboard", async () => {
      renderAt("/b/BKK");
      await screen.findByRole("heading", { name: "Dashboard" });

      await choose("CNX — Chiang Mai");

      await waitFor(() => expect(location()).toBe("/b/CNX"));
      expect(
        await screen.findByRole("heading", { name: "Dashboard" }),
      ).toBeInTheDocument();
    });

    it("from a product's edit page lands on the products list of the other branch", async () => {
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      await screen.findByRole("textbox", { name: "Name" });

      await choose("CNX — Chiang Mai");

      await screen.findByRole("heading", { name: "Products" });
      expect(location()).toMatch(/^\/b\/CNX\/products(\?|$)/);
      expect(location()).not.toContain(prod.oxford);
    });

    it("asks first on a page with unsaved changes; a no keeps the page and the old branch in the select", async () => {
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      const name = await screen.findByRole("textbox", { name: "Name" });
      await waitFor(() => expect(name).toHaveValue("Oxford Shirt"));
      fireEvent.change(name, { target: { value: "Unsaved" } });
      vi.mocked(window.confirm).mockReturnValue(false);

      await choose("CNX — Chiang Mai");

      await waitFor(() => expect(window.confirm).toHaveBeenCalledTimes(1));
      expect(location()).toBe(`/b/BKK/products/${prod.oxford}/edit`);
      expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(
        "Unsaved",
      );
      expect(shown()).toBe("BKK — Bangkok");
    });

    it("asks first on a page with unsaved changes; a yes goes to the other branch", async () => {
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      const name = await screen.findByRole("textbox", { name: "Name" });
      await waitFor(() => expect(name).toHaveValue("Oxford Shirt"));
      fireEvent.change(name, { target: { value: "Unsaved" } });

      await choose("CNX — Chiang Mai");

      await screen.findByRole("heading", { name: "Products" });
      expect(window.confirm).toHaveBeenCalledTimes(1);
      expect(location()).toMatch(/^\/b\/CNX\/products/);
    });
  });

  describe("switching", () => {
    it("empties Refine's cached data, and cancels what is on its way", async () => {
      const remove = vi.spyOn(QueryClient.prototype, "removeQueries");
      const cancel = vi.spyOn(QueryClient.prototype, "cancelQueries");
      await openStock();
      remove.mockClear();
      cancel.mockClear();

      await choose("CNX — Chiang Mai");
      await screen.findByText("BG-TOTE-ONE");

      expect(remove).toHaveBeenCalledWith({ queryKey: ["data"] });
      expect(cancel).toHaveBeenCalledWith({ queryKey: ["data"] });
    });

    it("never shows one branch's rows under the other's name, while the new rows are on their way", async () => {
      await openStock();
      const release = api.hold(
        "GET /api/v1/stock-levels",
        (call) => sentBranch(call) === branch.cnx,
      );
      const watch = watchForLeaks("Branch: CNX", bangkokOnly);

      await choose("CNX — Chiang Mai");
      await screen.findByText("Branch: CNX — Chiang Mai");
      // The answer is still held: the page has nothing of Bangkok's.
      await new Promise((resolve) => setTimeout(resolve, 100));
      for (const sku of bangkokOnly) {
        expect(screen.queryByText(sku)).not.toBeInTheDocument();
      }
      expect(screen.queryByText("TS-BASIC-M")).not.toBeInTheDocument();
      expect(stockCalls(api).at(-1)).toBeDefined();

      release();
      await screen.findByText("BG-TOTE-ONE");
      watch.stop();
      expect(watch.leaks).toEqual([]);
      expect(skus()).toEqual(["BG-TOTE-ONE", "TS-BASIC-M"]);
    });

    it("ignores a Bangkok answer that arrives after the switch, and says nothing about it", async () => {
      const release = api.hold(
        "GET /api/v1/stock-levels",
        (call) => sentBranch(call) === branch.bkk,
      );
      renderAt("/b/BKK/stock");
      await screen.findByRole("heading", { name: "Stock" });
      await waitFor(() => expect(stockCalls(api)).toHaveLength(1));

      await choose("CNX — Chiang Mai");
      await screen.findByText("BG-TOTE-ONE");
      release();
      await new Promise((resolve) => setTimeout(resolve, 150));

      expect(skus()).toEqual(["BG-TOTE-ONE", "TS-BASIC-M"]);
      for (const sku of bangkokOnly) {
        expect(screen.queryByText(sku)).not.toBeInTheDocument();
      }
      expect(
        document.querySelectorAll(".ant-notification-notice"),
      ).toHaveLength(0);
      expect(
        screen.queryByText("Could not load stock."),
      ).not.toBeInTheDocument();
    });

    it("clears the cache on Back and Forward across branches too, and keeps the rows apart", async () => {
      await openStock();
      await choose("CNX — Chiang Mai");
      await screen.findByText("BG-TOTE-ONE");
      const remove = vi.spyOn(QueryClient.prototype, "removeQueries");
      remove.mockClear();
      const release = api.hold(
        "GET /api/v1/stock-levels",
        (call) => sentBranch(call) === branch.bkk,
      );
      const watch = watchForLeaks("Branch: BKK", chiangMaiOnly);

      act(() => window.history.back());

      await screen.findByText("Branch: BKK — Bangkok");
      expect(location()).toMatch(/^\/b\/BKK\/stock/);
      await new Promise((resolve) => setTimeout(resolve, 100));
      expect(screen.queryByText("BG-TOTE-ONE")).not.toBeInTheDocument();
      expect(remove).toHaveBeenCalledWith({ queryKey: ["data"] });
      expect(shown()).toBe("BKK — Bangkok");
      release();
      await screen.findByText("JE-SLIM-32");
      watch.stop();
      expect(watch.leaks).toEqual([]);
      expect(skus()).toEqual(["JE-SLIM-32", "TS-BASIC-L", "TS-BASIC-M"]);

      remove.mockClear();
      const releaseForward = api.hold(
        "GET /api/v1/stock-levels",
        (call) => sentBranch(call) === branch.cnx,
      );
      act(() => window.history.forward());

      await screen.findByText("Branch: CNX — Chiang Mai");
      await new Promise((resolve) => setTimeout(resolve, 100));
      for (const sku of bangkokOnly) {
        expect(screen.queryByText(sku)).not.toBeInTheDocument();
      }
      expect(remove).toHaveBeenCalledWith({ queryKey: ["data"] });
      releaseForward();
      await screen.findByText("BG-TOTE-ONE");
    });

    it("empties the cache on the way out to the profile, so another branch starts clean", async () => {
      await openStock("/b/CNX/stock");
      await screen.findByText("BG-TOTE-ONE");

      fireEvent.click(
        await screen.findByRole("button", { name: /Account menu/ }),
      );
      fireEvent.click(await screen.findByRole("link", { name: "Profile" }));
      await screen.findByRole("heading", { name: "Profile" });
      expect(getActiveBranch()).toBeUndefined();
      await choose("BKK — Bangkok");
      await screen.findByRole("heading", { name: "Dashboard" });
      const release = api.hold("GET /api/v1/stock-levels");
      fireEvent.click(await screen.findByRole("link", { name: "Stock" }));
      await screen.findByText("Branch: BKK — Bangkok");
      await new Promise((resolve) => setTimeout(resolve, 100));

      expect(screen.queryByText("BG-TOTE-ONE")).not.toBeInTheDocument();
      release();
      await screen.findByText("JE-SLIM-32");
    });
  });

  describe("an assignment removed while the page is open", () => {
    it("is noticed from a 403 `no access to this branch`: /me is read again and the page says so", async () => {
      await openStock("/b/CNX/stock");
      await screen.findByText("BG-TOTE-ONE");
      const asked = meCalls(api).length;
      api.state.branches = [bkk];

      fireEvent.click(screen.getByRole("columnheader", { name: "On hand" }));

      expect(
        await screen.findByText("You do not have access to this branch."),
      ).toBeInTheDocument();
      expect(meCalls(api)).toHaveLength(asked + 1);
      expect(
        screen.getByRole("link", { name: "BKK — Bangkok" }),
      ).toHaveAttribute("href", "/b/BKK/stock");
      expect(
        screen.queryByRole("link", { name: "CNX — Chiang Mai" }),
      ).not.toBeInTheDocument();
    });

    it("reads /me once, not in a loop, when the server keeps saying it", async () => {
      api.on("GET /api/v1/stock-levels", () =>
        apiError(403, "no access to this branch"),
      );
      renderAt("/b/BKK/stock");
      expect(
        await screen.findByText("Could not load stock."),
      ).toBeInTheDocument();
      await waitFor(() => expect(meCalls(api)).toHaveLength(2));

      // A new search is a new query that fails the same way. (Retry would not
      // do: Refine reports an error to the auth provider once per message.)
      const asked = stockCalls(api).length;
      type(searchBox(), "tee");
      fireEvent.keyDown(searchBox(), { key: "Enter", keyCode: 13 });
      await waitFor(() =>
        expect(stockCalls(api).length).toBeGreaterThan(asked),
      );
      await new Promise((resolve) => setTimeout(resolve, 150));

      expect(meCalls(api)).toHaveLength(2);
      expect(screen.getByText("Could not load stock.")).toBeInTheDocument();
      expect(location()).toMatch(/^\/b\/BKK\/stock/);
    });

    it("is not triggered by another 403", async () => {
      api.on("GET /api/v1/stock-levels", () =>
        apiError(403, "invalid csrf token"),
      );
      renderAt("/b/BKK/stock");
      await screen.findByText("Could not load stock.");
      await new Promise((resolve) => setTimeout(resolve, 100));

      expect(meCalls(api)).toHaveLength(1);
    });
  });
});
