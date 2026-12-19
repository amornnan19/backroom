import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient } from "@tanstack/react-query";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "./App";
import { setActiveBranch } from "./api/http";
import type { Permissions } from "./api";
import {
  allowed,
  createAccessControlProvider,
} from "./providers/access-control";
import { resetSession } from "./providers/auth-provider";
import {
  apiError,
  branch,
  installFakeApi,
  permissionsOf,
  prod,
  role,
} from "./test/fake-api";

type Api = ReturnType<typeof installFakeApi>;

const permissionsKey = "GET /api/v1/auth/permissions";

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

function location() {
  return window.location.pathname + window.location.search;
}

const pause = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

// The sider's items, top to bottom.
function siderItems() {
  return screen.queryAllByRole("menuitem").map((item) => item.textContent);
}

const held = (
  permissions: string[],
  global_permissions: string[] = [],
): Permissions => ({
  branch_id: branch.bkk,
  role: "x",
  permissions,
  global_permissions,
});

describe("the access control provider", () => {
  it("answers a branch resource from `permissions` and a global one from `global_permissions`", () => {
    const only = held(["stock:list", "dashboard:show"], ["products:list"]);
    // `stock-levels` is the permission resource `stock`.
    expect(allowed(only, "stock-levels", "list")).toBe(true);
    expect(allowed(only, "stock-levels", "show")).toBe(false);
    expect(allowed(only, "products", "list")).toBe(true);
    // Not the other way round: a global resource does not read `permissions`.
    const branchOnly = held(["products:list", "suppliers:list"], []);
    expect(allowed(branchOnly, "products", "list")).toBe(false);
    expect(allowed(branchOnly, "suppliers", "list")).toBe(false);
    // A branch resource does not read `global_permissions`.
    expect(allowed(held([], ["stock:list"]), "stock-levels", "list")).toBe(
      false,
    );
    // The dashboard is asked for as a list and held as `show`.
    expect(allowed(only, "dashboard", "list")).toBe(true);
  });

  it("passes named actions through and refuses what it does not know", () => {
    const some = held([], ["products:view_cost", "products:list"]);
    expect(allowed(some, "products", "view_cost")).toBe(true);
    expect(allowed(some, "products", "adjust")).toBe(false);
    expect(allowed(some, "products", "clone")).toBe(false);
    expect(allowed(some, "orders", "list")).toBe(false);
    expect(allowed(some, "nothing", "list")).toBe(false);
    expect(allowed(some, undefined, "list")).toBe(false);
  });

  describe("`can`", () => {
    let api: Api;
    beforeEach(() => {
      resetSession();
      api = installFakeApi({ signedIn: true });
    });
    afterEach(() => {
      setActiveBranch(undefined);
      vi.unstubAllGlobals();
    });

    it("answers from the permissions of the active branch, read once", async () => {
      const provider = createAccessControlProvider(new QueryClient());
      setActiveBranch(branch.bkk);
      api.state.held = ["products:list"];
      expect(
        await provider.can({ resource: "products", action: "list" }),
      ).toEqual({ can: true });
      expect(
        await provider.can({ resource: "products", action: "edit" }),
      ).toEqual({ can: false });
      expect(
        await provider.can({ resource: "suppliers", action: "list" }),
      ).toEqual({ can: false });
      expect(api.called(permissionsKey)).toHaveLength(1);
      expect(api.called(permissionsKey)[0]!.headers.get("X-Branch-Id")).toBe(
        branch.bkk,
      );
    });

    it("says no without a branch, and when the permissions cannot be read", async () => {
      const provider = createAccessControlProvider(new QueryClient());
      expect(
        await provider.can({ resource: "products", action: "list" }),
      ).toEqual({ can: false });
      setActiveBranch(branch.bkk);
      api.on(permissionsKey, () => apiError(500, "boom"));
      expect(
        await provider.can({ resource: "products", action: "list" }),
      ).toEqual({ can: false });
    });

    it("never answers from another branch's result", async () => {
      const client = new QueryClient();
      const provider = createAccessControlProvider(client);
      api.state.heldByBranch = {
        [branch.bkk]: ["stock:list"],
        [branch.cnx]: [],
      };
      api.state.held = [];
      setActiveBranch(branch.bkk);
      expect(
        await provider.can({ resource: "stock-levels", action: "list" }),
      ).toEqual({ can: true });
      setActiveBranch(branch.cnx);
      expect(
        await provider.can({ resource: "stock-levels", action: "list" }),
      ).toEqual({ can: false });
      expect(api.called(permissionsKey)).toHaveLength(2);
    });
  });
});

describe("access control in the app", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("while the permissions load", () => {
    it("shows neither the page nor the refusal, and no sider item", async () => {
      const release = api.hold(permissionsKey);
      renderAt("/b/BKK/suppliers");
      await screen.findByRole("status", { name: "Loading permissions" });
      await pause(150);

      expect(
        screen.queryByRole("heading", { name: "Suppliers" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByText(/You do not have permission/),
      ).not.toBeInTheDocument();
      expect(siderItems()).toEqual([]);
      expect(api.called("GET /api/v1/suppliers")).toHaveLength(0);

      release();
      await screen.findByRole("heading", { name: "Suppliers" });
      await waitFor(() => expect(siderItems()).toContain("Suppliers"));
    });

    it("shows an inline failure with Retry when they cannot be read", async () => {
      api.on(permissionsKey, () => apiError(500, "boom"));
      renderAt("/b/BKK/suppliers");

      expect(
        await screen.findByText("Could not load your permissions."),
      ).toBeInTheDocument();
      expect(
        screen.queryByRole("heading", { name: "Suppliers" }),
      ).not.toBeInTheDocument();

      api.off(permissionsKey);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await screen.findByRole("heading", { name: "Suppliers" });
      expect(
        screen.queryByText("Could not load your permissions."),
      ).not.toBeInTheDocument();
    });
  });

  describe("a request answered 403 `forbidden`", () => {
    it("reads the permissions once more, once, and the page follows them", async () => {
      renderAt("/b/BKK/suppliers");
      await screen.findByRole("heading", { name: "Suppliers" });
      expect(api.called(permissionsKey)).toHaveLength(1);

      // The role lost the permission while the page was open.
      api.state.held = api.state.held.filter((p) => p !== "suppliers:list");
      fireEvent.click(screen.getByRole("columnheader", { name: "Name" }));
      api.on("GET /api/v1/suppliers", () => apiError(403, "forbidden"));
      fireEvent.click(screen.getByRole("columnheader", { name: "Name" }));

      expect(
        await screen.findByText("You do not have permission to see this page."),
      ).toBeInTheDocument();
      await pause(300);
      expect(api.called(permissionsKey)).toHaveLength(2);
    });

    it("does not loop when the answer keeps being 403", async () => {
      api.on(permissionsKey, (call) =>
        call.headers.get("X-Branch-Id") === branch.bkk
          ? apiError(403, "forbidden")
          : apiError(500, "boom"),
      );
      renderAt("/b/BKK/suppliers");
      await screen.findByText("Could not load your permissions.");
      await pause(400);
      // The first read, and the one re-read the 403 asked for.
      expect(api.called(permissionsKey)).toHaveLength(2);
    });
  });

  describe("another branch", () => {
    // The switch is driven with native events outside act(), as a browser does.
    beforeEach(() => {
      (
        globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
      ).IS_REACT_ACT_ENVIRONMENT = false;
    });
    afterEach(() => {
      (
        globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
      ).IS_REACT_ACT_ENVIRONMENT = true;
    });

    it("never shows a protected page of the old branch under the new one while its permissions are on their way", async () => {
      // Nothing is held over global data: what shows is the branch's role.
      api.state.held = [];
      api.state.heldByBranch = {
        [branch.bkk]: permissionsOf("owner"),
        [branch.cnx]: ["dashboard:show"],
      };
      renderAt("/b/BKK/stock");
      await screen.findByText("JE-SLIM-32");
      const release = api.hold(
        permissionsKey,
        (call) => call.headers.get("X-Branch-Id") === branch.cnx,
      );

      document
        .querySelector(".backroom-branch-select .ant-select-selector")!
        .dispatchEvent(new MouseEvent("mousedown", { bubbles: true }));
      const option = await waitFor(() => {
        const found = document.querySelector(
          '.ant-select-item-option[title="CNX — Chiang Mai"]',
        );
        expect(found).not.toBeNull();
        return found!;
      });
      const seen: string[] = [];
      const watch = () => {
        const text = document.body.textContent ?? "";
        if (
          /Stock\b/.test(
            [...document.querySelectorAll("h2")]
              .map((h) => h.textContent)
              .join(),
          ) ||
          siderItems().includes("Stock") ||
          text.includes("JE-SLIM-32") ||
          text.includes("You do not have permission")
        ) {
          seen.push(location());
        }
      };
      const observer = new MutationObserver(watch);
      observer.observe(document.body, {
        childList: true,
        subtree: true,
        characterData: true,
      });
      option.dispatchEvent(new MouseEvent("click", { bubbles: true }));
      await waitFor(() => expect(location()).toBe("/b/CNX/stock"));
      await screen.findByRole("status", { name: "Loading permissions" });
      await pause(200);
      watch();
      observer.disconnect();
      expect(seen).toEqual([]);

      release();
      // CNX's role may open the dashboard only.
      await screen.findByText("You do not have permission to see this page.");
      fireEvent.click(screen.getByRole("button", { name: "Go to Dashboard" }));
      await waitFor(() => expect(location()).toBe("/b/CNX"));
      expect(siderItems()).toEqual(["Dashboard"]);
    });
  });

  describe("as the seeded cashier", () => {
    beforeEach(() => {
      api.state.held = permissionsOf("cashier");
    });

    it("shows exactly the sider items the cashier may list", async () => {
      renderAt("/b/BKK/categories");
      await screen.findByRole("heading", { name: "Categories" });
      await waitFor(() =>
        expect(siderItems()).toEqual(["Categories", "Products", "Stock"]),
      );
    });

    it("answers a page it may not see with the shared page and a link to the first it may", async () => {
      renderAt("/b/BKK/suppliers");

      expect(
        await screen.findByText("You do not have permission to see this page."),
      ).toBeInTheDocument();
      expect(
        screen.getByText("Ask an owner if you need access."),
      ).toBeVisible();
      expect(
        screen.getByRole("button", { name: "Go to Categories" }),
      ).toBeVisible();
      expect(screen.getByRole("main")).toContainElement(
        screen.getByText("You do not have permission to see this page."),
      );
      expect(
        screen.queryByRole("heading", { name: "Suppliers" }),
      ).not.toBeInTheDocument();
      expect(api.called("GET /api/v1/suppliers")).toHaveLength(0);
    });

    it("lands on the first permitted item when the dashboard is not its", async () => {
      renderAt("/b/BKK");

      await screen.findByRole("heading", { name: "Categories" });
      expect(location()).toBe("/b/BKK/categories");
      expect(
        screen.queryByRole("heading", { name: "Dashboard" }),
      ).not.toBeInTheDocument();
    });

    it("shows the products without New product, Edit, Delete, a selection column or a link on the name", async () => {
      renderAt("/b/BKK/products");
      await screen.findByText("Oxford Shirt");

      expect(
        screen.queryByRole("button", { name: "New product" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("link", { name: /^Edit / }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Delete / }),
      ).not.toBeInTheDocument();
      expect(screen.queryByRole("checkbox")).not.toBeInTheDocument();
      expect(
        screen.queryByRole("region", { name: "Bulk actions" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("columnheader", { name: "Actions" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("link", { name: "Oxford Shirt" }),
      ).not.toBeInTheDocument();
    });

    it("answers the create and the edit page with the shared page", async () => {
      renderAt("/b/BKK/products/new");
      await screen.findByText("You do not have permission to see this page.");
      expect(
        screen.queryByRole("heading", { name: "New product" }),
      ).not.toBeInTheDocument();
      cleanup();

      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      await screen.findByText("You do not have permission to see this page.");
      expect(api.called(`GET /api/v1/products/${prod.oxford}`)).toHaveLength(0);
    });
  });

  it("says so when the role holds nothing in the branch", async () => {
    api.state.held = [];
    renderAt("/b/BKK");

    expect(
      await screen.findByText(
        "You do not have permission to see anything in this branch.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /^Go to/ }),
    ).not.toBeInTheDocument();
    expect(siderItems()).toEqual([]);
    expect(location()).toBe("/b/BKK");
  });

  it("opens the dashboard for a role that holds it", async () => {
    renderAt("/b/BKK");
    await screen.findByRole("heading", { name: "Dashboard" });
    expect(location()).toBe("/b/BKK");
  });

  describe("a control the user may not use is absent", () => {
    it("on the suppliers list", async () => {
      api.state.held = ["suppliers:list"];
      renderAt("/b/BKK/suppliers");
      await screen.findByText("Example Textiles Co.");

      expect(
        screen.queryByRole("button", { name: "New supplier" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Edit / }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Delete / }),
      ).not.toBeInTheDocument();
    });

    it("on the suppliers list, each by its own action", async () => {
      api.state.held = ["suppliers:list", "suppliers:edit"];
      renderAt("/b/BKK/suppliers");
      await screen.findByText("Example Textiles Co.");

      expect(
        screen.getAllByRole("button", { name: /^Edit / }).length,
      ).toBeGreaterThan(0);
      expect(
        screen.queryByRole("button", { name: /^Delete / }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: "New supplier" }),
      ).not.toBeInTheDocument();
    });

    it("on the roles list", async () => {
      api.state.held = ["roles:list"];
      renderAt("/b/BKK/roles");
      await screen.findByText("cashier");

      expect(
        screen.queryByRole("button", { name: "New role" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Edit / }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Delete / }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("columnheader", { name: "Actions" }),
      ).not.toBeInTheDocument();
    });

    it("on the roles list, its own page when the list is refused", async () => {
      api.on("GET /api/v1/roles", () => apiError(403, "forbidden"));
      renderAt("/b/BKK/roles");
      await screen.findByText("You do not have permission to see this page.");
      expect(screen.queryByRole("table")).toBeNull();
      expect(role.owner).toBeDefined();
    });

    it("in the categories: no New category, no row menu, no drag handles", async () => {
      api.state.held = ["categories:list"];
      renderAt("/b/BKK/categories");
      await screen.findByText("T-Shirts");

      expect(
        screen.queryByRole("button", { name: "New category" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: /^Actions for / }),
      ).not.toBeInTheDocument();
      expect(document.querySelector(".ant-tree-draggable-icon")).toBeNull();
    });

    it("in the categories: each menu item by its own action, and drag handles for edit", async () => {
      api.state.held = ["categories:list", "categories:create"];
      renderAt("/b/BKK/categories");
      await screen.findByText("T-Shirts");
      expect(
        screen.getByRole("button", { name: "New category" }),
      ).toBeVisible();
      expect(document.querySelector(".ant-tree-draggable-icon")).toBeNull();
      fireEvent.click(
        screen.getByRole("button", { name: "Actions for T-Shirts" }),
      );
      await screen.findByRole("menuitem", { name: "Add subcategory" });
      for (const name of [
        "Rename",
        "Move up",
        "Move down",
        "Move to…",
        "Delete",
      ]) {
        expect(
          screen.queryByRole("menuitem", { name: new RegExp(`^${name}`) }),
        ).not.toBeInTheDocument();
      }
      cleanup();

      api.state.held = [
        "categories:list",
        "categories:edit",
        "categories:delete",
      ];
      renderAt("/b/BKK/categories");
      await screen.findByText("T-Shirts");
      expect(
        screen.queryByRole("button", { name: "New category" }),
      ).not.toBeInTheDocument();
      expect(document.querySelector(".ant-tree-draggable-icon")).not.toBeNull();
      fireEvent.click(
        screen.getByRole("button", { name: "Actions for T-Shirts" }),
      );
      await screen.findByRole("menuitem", { name: "Rename" });
      expect(
        screen.queryByRole("menuitem", { name: "Add subcategory" }),
      ).not.toBeInTheDocument();
      expect(
        screen.getByRole("menuitem", { name: /^Delete/ }),
      ).toBeInTheDocument();
    });

    it("in the product bulk bar, by action; with none, no selection column and no bar", async () => {
      api.state.held = ["products:list", "products:edit"];
      renderAt("/b/BKK/products");
      await screen.findByText("Oxford Shirt");
      fireEvent.click(
        screen.getByRole("checkbox", { name: "Select Oxford Shirt" }),
      );
      const bar = await screen.findByRole("region", { name: "Bulk actions" });
      expect(
        within(bar).getByRole("button", { name: "Change price" }),
      ).toBeVisible();
      expect(
        within(bar).getByRole("button", { name: "Archive" }),
      ).toBeVisible();
      expect(
        within(bar).queryByRole("button", { name: /^Delete/ }),
      ).not.toBeInTheDocument();
      cleanup();

      api.state.held = ["products:list", "products:delete"];
      renderAt("/b/BKK/products");
      await screen.findByText("Oxford Shirt");
      fireEvent.click(screen.getByRole("checkbox", { name: "Select Dad Cap" }));
      const only = await screen.findByRole("region", { name: "Bulk actions" });
      expect(
        within(only).getByRole("button", { name: /^Delete/ }),
      ).toBeVisible();
      expect(
        within(only).queryByRole("button", { name: "Change price" }),
      ).not.toBeInTheDocument();
      expect(
        within(only).queryByRole("button", { name: "Archive" }),
      ).not.toBeInTheDocument();
      expect(
        screen.queryByRole("link", { name: /^Edit / }),
      ).not.toBeInTheDocument();
    });

    it("on the product list: New product by create, the name link and Edit by edit", async () => {
      api.state.held = ["products:list", "products:create"];
      renderAt("/b/BKK/products");
      await screen.findByText("Oxford Shirt");
      expect(screen.getByRole("button", { name: "New product" })).toBeVisible();
      expect(
        screen.queryByRole("link", { name: "Oxford Shirt" }),
      ).not.toBeInTheDocument();
      cleanup();

      api.state.held = ["products:list", "products:edit"];
      renderAt("/b/BKK/products");
      await screen.findByText("Oxford Shirt");
      expect(
        screen.queryByRole("button", { name: "New product" }),
      ).not.toBeInTheDocument();
      expect(screen.getByRole("link", { name: "Oxford Shirt" })).toBeVisible();
      expect(
        screen.getByRole("link", { name: "Edit Oxford Shirt" }),
      ).toBeVisible();
    });

    it("in the product image field: no upload and no replace without uploads:create", async () => {
      api.state.held = [
        "products:list",
        "products:show",
        "products:edit",
        "categories:list",
      ];
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      await screen.findByRole("heading", { name: "Oxford Shirt" });

      const field = screen.getByRole("group", { name: "Image" });
      expect(within(field).getByText("No image")).toBeVisible();
      expect(within(field).queryByText("Upload")).not.toBeInTheDocument();
      cleanup();

      api.state.held = [
        "products:list",
        "products:show",
        "products:edit",
        "categories:list",
        "uploads:create",
      ];
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      await screen.findByRole("heading", { name: "Oxford Shirt" });
      expect(
        within(screen.getByRole("group", { name: "Image" })).getByText(
          "Upload",
        ),
      ).toBeVisible();
    });
  });
});
