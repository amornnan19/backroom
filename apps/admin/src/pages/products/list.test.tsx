import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetSession } from "../../providers/auth-provider";
import { apiError, cat, installFakeApi, prod } from "../../test/fake-api";
import {
  advance,
  filtersOf,
  listCalls,
  location,
  openSelect,
  pickOption,
  pickTreeNode,
  renderAt,
  type,
  type Api,
} from "./test-utils";

const list = "GET /api/v1/products";

async function openList(api: Api, path = "/products") {
  renderAt(path);
  await screen.findByRole("heading", { name: "Products" });
  await screen.findByText("Basic T-Shirt");
  return api;
}

// The product names of the table, top to bottom.
function order() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((row) =>
      (within(row).getAllByRole("cell")[2]!.textContent ?? "").replace(
        "Deleting…",
        "",
      ),
    );
}

function rowOf(name: string) {
  return screen.getByText(name).closest("tr") as HTMLElement;
}

const header = (name: string) => screen.getByRole("columnheader", { name });

// Opens the Filters panel and returns what is in it.
async function openPanel() {
  fireEvent.click(screen.getByRole("button", { name: /^Filters/ }));
  const apply = await screen.findByRole("button", { name: "Apply" });
  return within(apply.closest("form") as HTMLElement);
}

describe("products list", () => {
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

  it("shows the rows, the total and an en dash for nothing", async () => {
    await openList(api);

    expect(screen.getByText("6 products")).toBeInTheDocument();
    expect(
      screen.getAllByRole("columnheader").map((cell) => cell.textContent),
    ).toEqual([
      "",
      "SKU",
      "Name",
      "Category",
      "Status",
      "Price",
      "Variants",
      "Updated",
      "Actions",
    ]);
    // The default order is by name.
    expect(order()).toEqual([
      "Basic T-Shirt",
      "Canvas Tote",
      "Dad Cap",
      "Leather Belt",
      "Oxford Shirt",
      "Slim Jeans",
    ]);
    const cells = within(rowOf("Basic T-Shirt"))
      .getAllByRole("cell")
      .map((cell) => cell.textContent);
    expect(cells.slice(1, 7)).toEqual([
      "TSHIRT-BASIC",
      "Basic T-Shirt",
      "T-Shirts",
      "Active",
      "฿290.00",
      "3",
    ]);
    const link = screen.getByRole("link", { name: "Basic T-Shirt" });
    expect(link).toHaveAttribute("href", `/b/BKK/products/${prod.tshirt}/edit`);
    expect(listCalls(api)[0]!.get("sort")).toBe("name");
    expect(listCalls(api)[0]!.get("per_page")).toBe("20");
  });

  it("has Products in the sider, after Categories", async () => {
    await openList(api);

    const menu = within(screen.getByRole("menu"));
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
    expect(menu.getByRole("link", { name: "Products" })).toHaveAttribute(
      "href",
      "/b/BKK/products",
    );
  });

  it("has a Status tag for each status", async () => {
    await openList(api);
    expect(within(rowOf("Dad Cap")).getByText("Draft")).toHaveClass("ant-tag");
    expect(within(rowOf("Basic T-Shirt")).getByText("Active")).toHaveClass(
      "ant-tag-green",
    );
    expect(within(rowOf("Leather Belt")).getByText("Archived")).toHaveClass(
      "backroom-tag-grey",
    );
  });

  it("goes to the form for a new product and for an edit", async () => {
    await openList(api);

    fireEvent.click(screen.getByRole("link", { name: "Basic T-Shirt" }));
    await screen.findByRole("heading", { name: "Basic T-Shirt" });
    expect(location()).toBe(`/b/BKK/products/${prod.tshirt}/edit`);
  });

  it("opens the form for a new product from New product", async () => {
    await openList(api);

    fireEvent.click(screen.getByRole("button", { name: "New product" }));
    await screen.findByRole("heading", { name: "New product" });
    expect(location()).toBe("/b/BKK/products/new");
  });

  describe("search", () => {
    it("sends one or group of name and sku once, 300 ms after typing stops", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openList(api);
      const before = listCalls(api).length;

      const box = screen.getByPlaceholderText("Search by name or SKU");
      type(box, "t");
      await advance(200);
      type(box, "to");
      await advance(200);
      type(box, "tote");
      await advance(250);
      expect(listCalls(api)).toHaveLength(before);
      await advance(100);

      await waitFor(() => expect(listCalls(api)).toHaveLength(before + 1));
      expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
        {
          operator: "or",
          value: [
            { field: "name", operator: "contains", value: "tote" },
            { field: "sku", operator: "contains", value: "tote" },
          ],
        },
      ]);
      await waitFor(() => expect(order()).toEqual(["Canvas Tote"]));
      expect(screen.getByText("1 product")).toBeInTheDocument();
      await advance(1000);
      expect(listCalls(api)).toHaveLength(before + 1);
    });

    it("finds a product by its SKU too", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openList(api);

      type(screen.getByPlaceholderText("Search by name or SKU"), "cap-");
      await advance(400);

      await waitFor(() => expect(order()).toEqual(["Dad Cap"]));
    });

    it("applies at once on Enter", async () => {
      await openList(api);

      const box = screen.getByPlaceholderText("Search by name or SKU");
      type(box, "belt");
      fireEvent.keyDown(box, { key: "Enter", code: "Enter", keyCode: 13 });
      fireEvent.keyPress(box, { key: "Enter", code: "Enter", charCode: 13 });

      await waitFor(() => expect(order()).toEqual(["Leather Belt"]));
    });
  });

  describe("filters", () => {
    it("filters by status", async () => {
      await openList(api);
      expect(screen.getByRole("button", { name: "Filters" })).toBeVisible();

      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Draft");
      await pickOption("Active");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "status", operator: "in", value: ["draft", "active"] },
        ]),
      );
      await waitFor(() =>
        expect(order()).toEqual([
          "Basic T-Shirt",
          "Canvas Tote",
          "Dad Cap",
          "Oxford Shirt",
          "Slim Jeans",
        ]),
      );
      expect(
        screen.getByRole("button", { name: "Filters (1)" }),
      ).toBeInTheDocument();
      expect(screen.getByText("Status: Draft, Active")).toBeInTheDocument();
    });

    it("filters by category", async () => {
      await openList(api);
      // The tags name the category from the tree, so it has to have loaded.
      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Category" }));
      await pickTreeNode("Tops");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "category.id", operator: "eq", value: cat.tops },
        ]),
      );
      await waitFor(() => expect(order()).toEqual(["Oxford Shirt"]));
      expect(screen.getByText("Category: Tops")).toBeInTheDocument();
    });

    it("filters by a price from and to, as between", async () => {
      await openList(api);
      const panel = await openPanel();
      type(panel.getByLabelText("Price from"), "300");
      type(panel.getByLabelText("Price to"), "790");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "price", operator: "between", value: [30000, 79000] },
        ]),
      );
      await waitFor(() =>
        expect(order()).toEqual([
          "Canvas Tote",
          "Leather Belt",
          "Oxford Shirt",
        ]),
      );
      expect(screen.getByText("Price: ฿300.00 – ฿790.00")).toBeInTheDocument();
    });

    it("filters by a price from only (gte) and a price to only (lte)", async () => {
      await openList(api);
      let panel = await openPanel();
      type(panel.getByLabelText("Price from"), "790");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "price", operator: "gte", value: 79000 },
        ]),
      );
      await waitFor(() =>
        expect(order()).toEqual(["Oxford Shirt", "Slim Jeans"]),
      );

      panel = await openPanel();
      type(panel.getByLabelText("Price from"), "");
      type(panel.getByLabelText("Price to"), "290");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "price", operator: "lte", value: 29000 },
        ]),
      );
      await waitFor(() =>
        expect(order()).toEqual(["Basic T-Shirt", "Dad Cap"]),
      );
    });

    it("refuses a price that is not an amount, and a range backwards", async () => {
      await openList(api);
      const before = listCalls(api).length;
      const panel = await openPanel();

      type(panel.getByLabelText("Price from"), "12.345");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      expect(
        await panel.findByText("Enter an amount like 1290.00."),
      ).toBeInTheDocument();

      type(panel.getByLabelText("Price from"), "500");
      type(panel.getByLabelText("Price to"), "100");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      expect(
        await panel.findByText("Price from cannot be more than Price to."),
      ).toBeInTheDocument();
      expect(listCalls(api)).toHaveLength(before);
    });

    describe("keyboard", () => {
      const trigger = () => screen.getByRole("button", { name: /^Filters/ });
      const gone = () =>
        waitFor(() =>
          expect(screen.queryByRole("button", { name: "Apply" })).toBeNull(),
        );

      it("puts focus on the Status field when the panel opens", async () => {
        await openList(api);
        const panel = await openPanel();

        await waitFor(() =>
          expect(document.activeElement).toBe(
            panel.getByRole("combobox", { name: "Status" }),
          ),
        );
      });

      it("closes on Escape from inside and returns focus to the button", async () => {
        await openList(api);
        const panel = await openPanel();

        fireEvent.keyDown(panel.getByLabelText("Price from"), {
          key: "Escape",
          code: "Escape",
        });

        await gone();
        expect(document.activeElement).toBe(trigger());
      });

      it("lets an open Status list take the first Escape", async () => {
        await openList(api);
        const panel = await openPanel();
        const status = panel.getByRole("combobox", { name: "Status" });
        openSelect(status);
        await screen.findByTitle("Active");

        fireEvent.keyDown(status, {
          key: "Escape",
          code: "Escape",
          keyCode: 27,
        });

        await waitFor(() =>
          expect(document.querySelector(".ant-select-open")).toBeNull(),
        );
        expect(
          screen.getByRole("button", { name: "Apply" }),
        ).toBeInTheDocument();
      });

      it("returns focus to the button on Tab from the last control", async () => {
        await openList(api);
        const panel = await openPanel();

        fireEvent.keyDown(panel.getByRole("button", { name: "Clear all" }), {
          key: "Tab",
          code: "Tab",
        });

        await gone();
        expect(document.activeElement).toBe(trigger());
      });

      it("returns focus to the button on Shift+Tab from the first control", async () => {
        await openList(api);
        const panel = await openPanel();

        fireEvent.keyDown(panel.getByRole("combobox", { name: "Status" }), {
          key: "Tab",
          code: "Tab",
          shiftKey: true,
        });

        await gone();
        expect(document.activeElement).toBe(trigger());
      });

      it("leaves Tab between the controls alone", async () => {
        await openList(api);
        const panel = await openPanel();

        fireEvent.keyDown(panel.getByLabelText("Price from"), {
          key: "Tab",
          code: "Tab",
        });

        expect(
          screen.getByRole("button", { name: "Apply" }),
        ).toBeInTheDocument();
      });
    });

    it("counts the filters that are on, and keeps the search apart", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openList(api);
      type(screen.getByPlaceholderText("Search by name or SKU"), "a");
      await advance(400);
      expect(
        screen.getByRole("button", { name: "Filters" }),
      ).toBeInTheDocument();

      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Active");
      type(panel.getByLabelText("Price to"), "1000");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await screen.findByRole("button", { name: "Filters (2)" });
      // Applying the panel left the search alone.
      expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
        expect.objectContaining({ operator: "or" }),
        { field: "status", operator: "in", value: ["active"] },
        { field: "price", operator: "lte", value: 100000 },
      ]);
    });

    it("removes a filter with the x of its tag", async () => {
      await openList(api);
      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Draft");
      type(panel.getByLabelText("Price to"), "500");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      await screen.findByText("Status: Draft");

      fireEvent.click(
        screen.getByRole("button", { name: "Remove filter Status: Draft" }),
      );

      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "price", operator: "lte", value: 50000 },
        ]),
      );
      expect(screen.queryByText("Status: Draft")).toBeNull();
      expect(screen.getByText("Price: up to ฿500.00")).toBeInTheDocument();
    });

    it("Clear all empties the panel's filters", async () => {
      await openList(api);
      let panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Archived");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      await screen.findByText("Status: Archived");
      await waitFor(() => expect(order()).toEqual(["Leather Belt"]));

      panel = await openPanel();
      fireEvent.click(panel.getByRole("button", { name: "Clear all" }));

      await waitFor(() => expect(order()).toHaveLength(6));
      expect(filtersOf(listCalls(api).at(-1)!)).toEqual([]);
      expect(screen.queryByText("Status: Archived")).toBeNull();
      expect(screen.getByRole("button", { name: "Filters" })).toBeVisible();
    });

    it("says nothing matches, and clears the search and the filters", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openList(api);
      type(screen.getByPlaceholderText("Search by name or SKU"), "zzz");
      await advance(400);

      expect(
        await screen.findByText("No products match your search and filters."),
      ).toBeInTheDocument();
      expect(screen.queryByText("No products yet.")).toBeNull();
      fireEvent.click(
        screen.getByRole("button", { name: "Clear search and filters" }),
      );

      await waitFor(() => expect(order()).toHaveLength(6));
      expect(screen.getByPlaceholderText("Search by name or SKU")).toHaveValue(
        "",
      );
    });
  });

  describe("sort", () => {
    it("opens sorted by name, and a click on another column replaces that", async () => {
      await openList(api);
      expect(header("Name")).toHaveAttribute("aria-sort", "ascending");

      fireEvent.click(header("Price"));

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("price"),
      );
      expect(header("Name")).not.toHaveAttribute("aria-sort");
      expect(header("Price")).toHaveAttribute("aria-sort", "ascending");
    });

    it("sorts by several columns, keeping the order they were chosen in", async () => {
      await openList(api);

      // Price first, then Status: the table lists its sorted columns in column
      // order (Status before Price), the page must not.
      fireEvent.click(header("Price"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("price"),
      );
      fireEvent.click(header("Status"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("price,status"),
      );
      fireEvent.click(header("Price"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-price,status"),
      );
      expect(
        screen.getByText("Sorted by Price descending, then Status ascending"),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(order()).toEqual([
          "Slim Jeans",
          "Oxford Shirt",
          "Leather Belt",
          "Canvas Tote",
          "Basic T-Shirt",
          "Dad Cap",
        ]),
      );
      expect(header("Price")).toHaveAttribute("aria-sort", "descending");
      expect(header("Status")).toHaveAttribute("aria-sort", "ascending");
    });

    it("breaks a tie with the next sort key", async () => {
      await openList(api);

      fireEvent.click(header("Status"));
      fireEvent.click(header("Price"));
      fireEvent.click(header("Price"));

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("status,-price"),
      );
      await waitFor(() =>
        expect(order()).toEqual([
          "Slim Jeans",
          "Oxford Shirt",
          "Canvas Tote",
          "Basic T-Shirt",
          "Leather Belt",
          "Dad Cap",
        ]),
      );
    });

    it("drops a column from the sort when its third click clears it", async () => {
      await openList(api);
      fireEvent.click(header("Price"));
      fireEvent.click(header("Status"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("price,status"),
      );
      // ascending, descending, then none.
      fireEvent.click(header("Price"));
      fireEvent.click(header("Price"));

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("status"),
      );
    });

    it("sorts by up to three columns and says so when a fourth is asked for", async () => {
      await openList(api);
      for (const name of ["Price", "Status", "Category"]) {
        fireEvent.click(header(name));
      }
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe(
          "price,status,category.name",
        ),
      );
      const calls = listCalls(api).length;

      fireEvent.click(header("SKU"));

      expect(
        await screen.findByText("Sort by at most 3 columns"),
      ).toBeInTheDocument();
      expect(listCalls(api)).toHaveLength(calls);
      expect(header("SKU")).not.toHaveAttribute("aria-sort");
    });

    it("sorts by Category on the category's name", async () => {
      await openList(api);
      fireEvent.click(header("Category"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("category.name"),
      );
      await waitFor(() => expect(order()[0]).toBe("Leather Belt"));
    });

    it("has no sort on Variants and Actions", async () => {
      await openList(api);
      expect(header("Variants")).not.toHaveClass(
        "ant-table-column-has-sorters",
      );
      expect(header("Actions")).not.toHaveClass("ant-table-column-has-sorters");
      for (const name of [
        "SKU",
        "Name",
        "Category",
        "Status",
        "Price",
        "Updated",
      ]) {
        expect(header(name)).toHaveClass("ant-table-column-has-sorters");
      }
    });
  });

  describe("the URL", () => {
    it("keeps the filters, two sort keys and the page, and restores them on a reload", async () => {
      await openList(api);
      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Active");
      type(panel.getByLabelText("Price from"), "290");
      type(panel.getByLabelText("Price to"), "1200");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));
      await waitFor(() => expect(order()).toHaveLength(4));
      fireEvent.click(header("Price"));
      fireEvent.click(header("Name"));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("price,name"),
      );
      const url = location();
      expect(url).toContain("filters");
      expect(url).toContain("sorters");

      cleanup();
      const second = installFakeApi({ signedIn: true });
      renderAt(url);

      await screen.findByText("Basic T-Shirt");
      const request = listCalls(second).at(-1)!;
      expect(request.get("sort")).toBe("price,name");
      expect(filtersOf(request)).toEqual([
        { field: "status", operator: "in", value: ["active"] },
        { field: "price", operator: "between", value: ["29000", "120000"] },
      ]);
      expect(screen.getByRole("button", { name: "Filters (2)" })).toBeVisible();
      expect(screen.getByText("Status: Active")).toBeInTheDocument();
      expect(
        screen.getByText("Price: ฿290.00 – ฿1,200.00"),
      ).toBeInTheDocument();
      expect(header("Price")).toHaveAttribute("aria-sort", "ascending");
      expect(header("Name")).toHaveAttribute("aria-sort", "ascending");
      await waitFor(() => expect(order()).toHaveLength(4));
    });

    it("fills the search box and the or group from the URL", async () => {
      const search =
        "?filters[0][operator]=or&filters[0][value][0][field]=name&filters[0][value][0][operator]=contains&filters[0][value][0][value]=tote&filters[0][value][1][field]=sku&filters[0][value][1][operator]=contains&filters[0][value][1][value]=tote";
      renderAt(`/products${search}`);

      await screen.findByText("Canvas Tote");
      expect(screen.getByPlaceholderText("Search by name or SKU")).toHaveValue(
        "tote",
      );
      expect(order()).toEqual(["Canvas Tote"]);
    });

    it("writes the filters to the address", async () => {
      await openList(api);
      const panel = await openPanel();
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Draft");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await waitFor(() =>
        expect(decodeURIComponent(location())).toContain(
          "filters[0][field]=status",
        ),
      );
      expect(decodeURIComponent(location())).toContain(
        "filters[0][value][0]=draft",
      );
    });

    it("goes to the page the URL names", async () => {
      renderAt("/products?currentPage=2&pageSize=2");
      await screen.findByText("Dad Cap");
      expect(listCalls(api).at(-1)!.get("page")).toBe("2");
      expect(listCalls(api).at(-1)!.get("per_page")).toBe("2");
      expect(order()).toEqual(["Dad Cap", "Leather Belt"]);
    });

    it("moves to the last page when the URL names one past the end", async () => {
      renderAt("/products?currentPage=9&pageSize=4");
      await screen.findByText("Oxford Shirt");
      await waitFor(() => expect(location()).toContain("currentPage=2"));
      expect(order()).toEqual(["Oxford Shirt", "Slim Jeans"]);
    });
  });

  describe("delete", () => {
    function useClock() {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    }

    it("offers Delete only on a draft", async () => {
      await openList(api);

      expect(
        screen.getByRole("button", { name: "Delete Dad Cap" }),
      ).toBeVisible();
      for (const name of [
        "Basic T-Shirt",
        "Canvas Tote",
        "Leather Belt",
        "Oxford Shirt",
        "Slim Jeans",
      ]) {
        expect(
          screen.queryByRole("button", { name: `Delete ${name}` }),
        ).toBeNull();
        expect(
          screen.getByRole("link", { name: `Edit ${name}` }),
        ).toBeVisible();
      }
    });

    it("keeps the row dimmed with Undo, then deletes it and says so", async () => {
      useClock();
      // A draft with no history.
      api.state.variantsInUse.clear();
      await openList(api);
      const before = order();

      fireEvent.click(screen.getByRole("button", { name: "Delete Dad Cap" }));
      await within(rowOf("Dad Cap")).findByText("Deleting…");
      expect(order()).toEqual(before);
      expect(rowOf("Dad Cap")).toHaveClass("backroom-pending");
      expect(
        within(rowOf("Dad Cap")).getByRole("button", {
          name: "Undo deleting Dad Cap",
        }),
      ).toBeVisible();
      expect(api.called(`DELETE /api/v1/products/${prod.cap}`)).toHaveLength(0);

      await advance(5500);

      await waitFor(() =>
        expect(api.called(`DELETE /api/v1/products/${prod.cap}`)).toHaveLength(
          1,
        ),
      );
      expect(await screen.findByText("Deleted “Dad Cap”.")).toBeInTheDocument();
      await waitFor(() => expect(screen.queryByText("Dad Cap")).toBeNull());
    });

    it("puts the row back on Undo and sends nothing", async () => {
      useClock();
      await openList(api);

      fireEvent.click(screen.getByRole("button", { name: "Delete Dad Cap" }));
      fireEvent.click(
        await screen.findByRole("button", { name: "Undo deleting Dad Cap" }),
      );
      await advance(6000);

      expect(api.called(`DELETE /api/v1/products/${prod.cap}`)).toHaveLength(0);
      await waitFor(() =>
        expect(
          screen.getByRole("button", { name: "Delete Dad Cap" }),
        ).toBeVisible(),
      );
      expect(screen.getByText("Dad Cap")).toBeVisible();
    });

    it("says a product with stock or order history cannot be deleted", async () => {
      useClock();
      await openList(api);

      fireEvent.click(screen.getByRole("button", { name: "Delete Dad Cap" }));
      await advance(5600);

      expect(
        await screen.findByText("Cannot delete product"),
      ).toBeInTheDocument();
      expect(
        screen.getByText("“Dad Cap” has stock or order history."),
      ).toBeInTheDocument();
      await waitFor(() => expect(screen.getByText("Dad Cap")).toBeVisible());
      expect(api.state.products.some((row) => row.id === prod.cap)).toBe(true);
    });

    it("says only drafts can be deleted when the product is not one any more", async () => {
      useClock();
      await openList(api);
      // Someone activated it since the list was read.
      api.state.products.find((row) => row.id === prod.cap)!.status = "active";

      fireEvent.click(screen.getByRole("button", { name: "Delete Dad Cap" }));
      await advance(5600);

      expect(
        await screen.findByText("Cannot delete product"),
      ).toBeInTheDocument();
      expect(
        screen.getByText("Only draft products can be deleted."),
      ).toBeInTheDocument();
    });
  });

  describe("empty and failing", () => {
    it("says there are no products yet, with one New product button", async () => {
      api.state.products = [];
      renderAt("/products");

      expect(await screen.findByText("No products yet.")).toBeVisible();
      expect(
        screen.getAllByRole("button", { name: "New product" }),
      ).toHaveLength(1);
      expect(screen.queryByPlaceholderText("Search by name or SKU")).toBeNull();
      expect(screen.queryByRole("button", { name: /^Filters/ })).toBeNull();
    });

    it("keeps the last rows when a reload fails, with Retry above them", async () => {
      await openList(api);
      api.on(list, () => apiError(503, "server busy"));

      fireEvent.click(header("Price"));

      expect(await screen.findByText("Could not load products.")).toBeVisible();
      expect(screen.getByText("Basic T-Shirt")).toBeVisible();
      expect(order()).toHaveLength(6);

      api.off(list);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() =>
        expect(screen.queryByText("Could not load products.")).toBeNull(),
      );
      await waitFor(() => expect(order()[0]).toBe("Dad Cap"));
    });

    it("says the server cannot be reached", async () => {
      api.on(list, () => {
        throw new TypeError("Failed to fetch");
      });
      renderAt("/products");

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeVisible();
    });
  });

  describe("on a phone", () => {
    beforeEach(() => {
      window.innerWidth = 390;
    });

    async function openPhone() {
      renderAt("/products");
      await screen.findByRole("heading", { name: "Products" });
      await screen.findByText("Basic T-Shirt");
    }

    it("shows cards with the status, SKU, category, price, variants and Updated", async () => {
      await openPhone();

      expect(screen.queryByRole("table")).toBeNull();
      const card = screen
        .getByText("Basic T-Shirt")
        .closest(".ant-card") as HTMLElement;
      expect(within(card).getByText("Active")).toBeVisible();
      expect(within(card).getByText("TSHIRT-BASIC · T-Shirts")).toBeVisible();
      expect(within(card).getByText("฿290.00 · 3 variants")).toBeVisible();
      expect(within(card).getByText(/^Updated/)).toBeVisible();
      expect(
        within(card).getByRole("link", { name: "Edit Basic T-Shirt" }),
      ).toHaveAttribute("href", `/b/BKK/products/${prod.tshirt}/edit`);
      expect(
        within(card).queryByRole("button", { name: /^Delete/ }),
      ).toBeNull();
      expect(screen.getAllByText(/ · 1 variant$/).length).toBeGreaterThan(0);
      expect(screen.getByText("6 products")).toBeVisible();
      // A draft has Delete.
      const cap = screen
        .getByText("Dad Cap")
        .closest(".ant-card") as HTMLElement;
      expect(
        within(cap).getByRole("button", { name: "Delete Dad Cap" }),
      ).toBeVisible();
    });

    it("sorts through the Sort by select", async () => {
      await openPhone();

      openSelect(screen.getByLabelText("Sort by"));
      for (const label of [
        "Name (A–Z)",
        "Name (Z–A)",
        "Price (low to high)",
        "Price (high to low)",
        "Recently updated",
      ]) {
        await waitFor(() =>
          expect(
            document.querySelector(`.ant-select-item-option[title="${label}"]`),
          ).not.toBeNull(),
        );
      }
      await pickOption("Price (high to low)");

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-price"),
      );
    });

    it("filters from a drawer at the bottom", async () => {
      await openPhone();

      fireEvent.click(screen.getByRole("button", { name: "Filters" }));
      const drawer = await screen.findByRole("dialog");
      expect(
        within(drawer).getByText("Filters", { selector: ".ant-drawer-title" }),
      ).toBeVisible();
      expect(drawer.closest(".ant-drawer")).toHaveClass("ant-drawer-bottom");
      const panel = within(
        within(drawer)
          .getByRole("button", { name: "Apply" })
          .closest("form") as HTMLElement,
      );
      openSelect(panel.getByRole("combobox", { name: "Status" }));
      await pickOption("Draft");
      fireEvent.click(panel.getByRole("button", { name: "Apply" }));

      await waitFor(() =>
        expect(filtersOf(listCalls(api).at(-1)!)).toEqual([
          { field: "status", operator: "in", value: ["draft"] },
        ]),
      );
      await screen.findByText("Status: Draft");
      expect(screen.getByRole("button", { name: "Filters (1)" })).toBeVisible();
    });
  });
});

// `act` and `render` stay imported for the tests that need them.
void act;
void render;
