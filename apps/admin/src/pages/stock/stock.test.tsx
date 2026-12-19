import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import { resetSession } from "../../providers/auth-provider";
import { apiError, installFakeApi } from "../../test/fake-api";

const list = "GET /api/v1/stock-levels";

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

function location() {
  return window.location.pathname + window.location.search;
}

// The list requests the page has sent, as their query parameters.
function listCalls(api: Api) {
  return api.calls
    .filter((call) => call.method === "GET")
    .filter((call) => /^\/api\/v1\/stock-levels(\?|$)/.test(call.path))
    .map((call) => new URL(call.path, "http://fake.test").searchParams);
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

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

const searchBox = () =>
  screen.getByRole("textbox", { name: "Search by SKU or name" });

describe("stock", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  it("shows the branch's levels with their numbers, and the branch under the heading", async () => {
    await openStock();

    expect(screen.getByText("Branch: BKK — Bangkok")).toBeInTheDocument();
    expect(
      screen.getAllByRole("columnheader").map((cell) => cell.textContent),
    ).toEqual([
      "SKU",
      "Variant",
      "Product",
      "On hand",
      "Reserved",
      "Available",
      "Updated",
      "Actions",
    ]);
    expect(skus()).toEqual(["JE-SLIM-32", "TS-BASIC-L", "TS-BASIC-M"]);
    const cells = within(
      screen.getByText("TS-BASIC-M").closest("tr") as HTMLElement,
    ).getAllByRole("cell");
    expect(cells.map((cell) => cell.textContent).slice(0, 6)).toEqual([
      "TS-BASIC-M",
      "M",
      "Basic T-Shirt",
      "12",
      "2",
      "10",
    ]);
    // Quantities are right-aligned and line up in a column.
    for (const cell of cells.slice(3, 6)) {
      expect(cell).toHaveClass("ant-table-cell", "backroom-num");
      expect(cell).toHaveStyle({ textAlign: "right" });
    }
    expect(screen.getByText("3 items")).toBeInTheDocument();
  });

  it("shows no row of another branch", async () => {
    await openStock("/b/CNX/stock");

    expect(skus()).toEqual(["BG-TOTE-ONE", "TS-BASIC-M"]);
    expect(screen.queryByText("JE-SLIM-32")).not.toBeInTheDocument();
    expect(screen.getByText("Branch: CNX — Chiang Mai")).toBeInTheDocument();
    // Chiang Mai's own numbers for the SKU both branches have.
    expect(screen.getByText("40")).toBeInTheDocument();
    expect(screen.getByText("2 items")).toBeInTheDocument();
  });

  it("counts one level as 1 item", async () => {
    api.state.stock = api.state.stock.slice(0, 1);
    renderAt("/b/BKK/stock");

    expect(await screen.findByText("1 item")).toBeInTheDocument();
  });

  it("is reached from the menu, between Products and Suppliers", async () => {
    renderAt("/");
    const menu = within(await screen.findByRole("menu"));
    await menu.findByText("Stock");
    expect(
      menu.getAllByRole("menuitem").map((item) => item.textContent),
    ).toEqual([
      "Dashboard",
      "Categories",
      "Products",
      "Stock",
      "Suppliers",
      "Staff",
      "Roles",
    ]);

    fireEvent.click(menu.getByRole("link", { name: "Stock" }));

    await screen.findByText("TS-BASIC-M");
    expect(location()).toMatch(/^\/b\/BKK\/stock(\?|$)/);
  });

  it("keeps Stock selected in the menu on every page of the stock group", async () => {
    const selected = () =>
      within(screen.getByRole("menu"))
        .getAllByRole("menuitem")
        .filter((item) => item.classList.contains("ant-menu-item-selected"))
        .map((item) => item.textContent);

    for (const path of [
      "/b/BKK/stock",
      "/b/BKK/stock/movements",
      "/b/BKK/stock/movements?reason=sale",
    ]) {
      renderAt(path);
      await screen.findByRole("heading", { name: "Stock" });
      await within(screen.getByRole("menu")).findByText("Stock");
      expect(selected(), path).toEqual(["Stock"]);
      cleanup();
    }
  });

  it("has one main landmark holding one page heading", async () => {
    await openStock();

    const main = screen.getByRole("main");
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(within(main).getAllByRole("heading")).toHaveLength(1);
  });

  describe("search", () => {
    it("sends an or group over the SKU and both names, once typing stops", async () => {
      await openStock();
      const before = listCalls(api).length;

      type(searchBox(), "tote");
      type(searchBox(), "jeans");

      await waitFor(() => expect(skus()).toEqual(["JE-SLIM-32"]));
      const sent = listCalls(api).slice(before);
      // One request for the text the user stopped on, not one a keystroke.
      expect(sent).toHaveLength(1);
      expect(JSON.parse(sent[0]!.get("filters")!)).toEqual([
        {
          operator: "or",
          value: [
            { field: "variant.sku", operator: "contains", value: "jeans" },
            { field: "variant.name", operator: "contains", value: "jeans" },
            { field: "product.name", operator: "contains", value: "jeans" },
          ],
        },
      ]);
      expect(screen.getByText("1 item")).toBeInTheDocument();
    });

    it("finds a level by its SKU, its variant's name or its product's name", async () => {
      await openStock("/b/CNX/stock");

      for (const text of ["bg-tote", "one size", "canvas"]) {
        type(searchBox(), text);
        fireEvent.keyDown(searchBox(), { key: "Enter", keyCode: 13 });
        await waitFor(() => expect(skus()).toEqual(["BG-TOTE-ONE"]));
      }
    });

    it("says nothing matches, and Clear search brings the rows back", async () => {
      await openStock();

      type(searchBox(), "zzz");
      fireEvent.keyDown(searchBox(), { key: "Enter", keyCode: 13 });

      expect(
        await screen.findByText("No stock matches your search."),
      ).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Clear search" }));

      expect(await screen.findByText("TS-BASIC-M")).toBeInTheDocument();
      expect(searchBox()).toHaveValue("");
      expect(
        screen.queryByText("No stock matches your search."),
      ).not.toBeInTheDocument();
    });

    it("keeps the search in the URL, and the box and rows come back from it", async () => {
      await openStock();
      type(searchBox(), "jeans");
      fireEvent.keyDown(searchBox(), { key: "Enter", keyCode: 13 });
      await waitFor(() => expect(skus()).toEqual(["JE-SLIM-32"]));
      const url = location();
      cleanup();

      renderAt(url);

      await waitFor(() => expect(skus()).toEqual(["JE-SLIM-32"]));
      expect(searchBox()).toHaveValue("jeans");
      expect(
        JSON.parse(listCalls(api).at(-1)!.get("filters")!)[0].operator,
      ).toBe("or");
    });
  });

  describe("sort and page", () => {
    it("sorts by SKU, On hand and Updated, and by nothing else", async () => {
      await openStock();

      const sortable = screen
        .getAllByRole("columnheader")
        .filter((cell) =>
          cell.classList.contains("ant-table-column-has-sorters"),
        )
        .map((cell) => cell.textContent);
      expect(sortable).toEqual(["SKU", "On hand", "Updated"]);
      expect(listCalls(api).at(-1)!.get("sort")).toBe("variant.sku");

      fireEvent.click(screen.getByRole("columnheader", { name: "On hand" }));
      await waitFor(() =>
        expect(skus()).toEqual(["JE-SLIM-32", "TS-BASIC-L", "TS-BASIC-M"]),
      );
      expect(listCalls(api).at(-1)!.get("sort")).toBe("on_hand");

      fireEvent.click(screen.getByRole("columnheader", { name: "On hand" }));
      await waitFor(() =>
        expect(skus()).toEqual(["TS-BASIC-M", "TS-BASIC-L", "JE-SLIM-32"]),
      );
      expect(listCalls(api).at(-1)!.get("sort")).toBe("-on_hand");
      expect(decodeURIComponent(location())).toContain("on_hand");
    });

    it("opens with the sort and page the URL names", async () => {
      renderAt(
        "/b/BKK/stock?currentPage=1&pageSize=2&sorters[0][field]=on_hand&sorters[0][order]=desc",
      );
      await screen.findByText("TS-BASIC-L");

      expect(skus()).toEqual(["TS-BASIC-M", "TS-BASIC-L"]);
      expect(listCalls(api).at(-1)!.get("sort")).toBe("-on_hand");
      expect(
        screen.getByRole("columnheader", { name: "On hand" }),
      ).toHaveAttribute("aria-sort", "descending");
    });

    it("pages through the rows and keeps the page in the URL", async () => {
      renderAt("/b/BKK/stock?currentPage=1&pageSize=2");
      await screen.findByText("TS-BASIC-L");
      expect(skus()).toEqual(["JE-SLIM-32", "TS-BASIC-L"]);

      fireEvent.click(screen.getByTitle("2"));

      expect(await screen.findByText("TS-BASIC-M")).toBeInTheDocument();
      expect(skus()).toEqual(["TS-BASIC-M"]);
      expect(listCalls(api).at(-1)!.get("page")).toBe("2");
      expect(decodeURIComponent(location())).toContain("currentPage=2");
    });
  });

  describe("states", () => {
    it("says there is no stock, and has no search box, when the branch has none", async () => {
      api.state.stock = [];
      renderAt("/b/BKK/stock");

      expect(
        await screen.findByText("No stock in this branch yet."),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole("textbox", { name: "Search by SKU or name" }),
      ).not.toBeInTheDocument();
    });

    it("shows a load failure inline, and Retry loads again", async () => {
      api.on(list, () => apiError(500, "internal server error"));
      renderAt("/b/BKK/stock");

      expect(
        await screen.findByText("Could not load stock."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      api.off(list);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      expect(await screen.findByText("TS-BASIC-M")).toBeInTheDocument();
      expect(
        screen.queryByText("Could not load stock."),
      ).not.toBeInTheDocument();
    });

    it("keeps the rows on screen, with the alert above them, when a load fails", async () => {
      await openStock();
      api.on(list, () => apiError(500, "internal server error"));

      fireEvent.click(screen.getByRole("columnheader", { name: "On hand" }));

      const alert = await screen.findByText("Could not load stock.");
      expect(screen.getByText("TS-BASIC-M")).toBeInTheDocument();
      expect(
        alert.compareDocumentPosition(screen.getByRole("table")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    });

    it("says the server cannot be reached when it does not answer", async () => {
      api.on(list, () => {
        throw new TypeError("Failed to fetch");
      });
      renderAt("/b/BKK/stock");

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
    });
  });

  describe("phone width", () => {
    async function openPhone() {
      window.innerWidth = 390;
      renderAt("/b/BKK/stock");
      await screen.findByText("TS-BASIC-M");
    }

    it("shows a card for each level, not a table", async () => {
      await openPhone();

      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      const card = screen.getByText("TS-BASIC-M").closest("li")!;
      expect(card).toHaveTextContent("M · Basic T-Shirt");
      expect(card).toHaveTextContent("On hand 12 · Reserved 2 · Available 10");
      expect(card).toHaveTextContent("Updated");
      expect(screen.getByText("3 items")).toBeInTheDocument();
    });

    it("sorts through a Sort by select", async () => {
      await openPhone();

      fireEvent.mouseDown(screen.getByRole("combobox", { name: "Sort by" }));
      fireEvent.click(
        await waitFor(() => {
          const option = document.querySelector(
            '.ant-select-item-option[title="On hand (most first)"]',
          );
          expect(option).not.toBeNull();
          return option!;
        }),
      );

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-on_hand"),
      );
    });
  });
});
