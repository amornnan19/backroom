import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetSession } from "./providers/auth-provider";
import { apiError, branch, installFakeApi, prod, role } from "./test/fake-api";
import { autoSaveDelayMs } from "./pages/products/edit";
import {
  advance,
  openSelect,
  patchBody,
  patches,
  pickTreeNode,
  renderAt,
  type,
  type Api,
} from "./pages/products/test-utils";

// A form page that was allowed when it opened stays on screen, with what was
// typed, when the permission goes (decision 1 of the round-2 plan).

const without = (api: Api, permission: string) => {
  api.state.held = api.state.held.filter((p) => p !== permission);
};
const box = (name: string) => screen.getByRole("textbox", { name });
const refused = "You do not have permission to see this page.";

describe("a form page whose permission goes while it is open", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    window.confirm = vi.fn(() => true);
    Element.prototype.scrollIntoView = vi.fn();
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  async function fillCreate() {
    renderAt("/b/BKK/products/new");
    await screen.findByRole("heading", { name: "New product" });
    type(box("Name"), "Polo Shirt");
    type(box("SKU"), "polo-1");
    openSelect(screen.getByRole("combobox", { name: "Category" }));
    await pickTreeNode("Tops");
    type(box("Price"), "1,290.50");
    type(box("Variant 1 SKU"), "polo-1-m");
    type(box("Variant 1 name"), "Polo Shirt M");
  }

  it("keeps the create page, shows the 403 inline and keeps every value", async () => {
    await fillCreate();
    without(api, "products:create");
    api.on("POST /api/v1/products", () => apiError(403, "forbidden"));
    fireEvent.click(screen.getByRole("button", { name: "Create product" }));

    expect(await screen.findByText("Your permissions changed.")).toBeVisible();
    expect(
      screen.getByText(
        "You can no longer create products. What you entered is kept until you leave this page.",
      ),
    ).toBeVisible();
    expect(
      await screen.findByText("You do not have permission to do this."),
    ).toBeVisible();
    expect(screen.queryByText(refused)).not.toBeInTheDocument();
    expect(box("Name")).toHaveValue("Polo Shirt");
    expect(box("SKU")).toHaveValue("POLO-1");
    expect(box("Price")).toHaveValue("1,290.50");
    expect(box("Variant 1 SKU")).toHaveValue("POLO-1-M");
    expect(box("Variant 1 name")).toHaveValue("Polo Shirt M");
    expect(api.called("POST /api/v1/products")).toHaveLength(1);
  });

  it("shows the refusal once the user has left the path and come back", async () => {
    await fillCreate();
    without(api, "products:create");
    api.on("POST /api/v1/products", () => apiError(403, "forbidden"));
    fireEvent.click(screen.getByRole("button", { name: "Create product" }));
    await screen.findByText("Your permissions changed.");

    fireEvent.click(screen.getByRole("link", { name: "Products" }));
    await screen.findByRole("heading", { name: "Products" });
    window.history.back();
    expect(await screen.findByText(refused)).toBeVisible();
    expect(
      screen.queryByRole("textbox", { name: "Name" }),
    ).not.toBeInTheDocument();
  });

  it("keeps the product edit page when the auto-save is refused", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    renderAt(`/b/BKK/products/${prod.oxford}/edit`);
    await screen.findByRole("heading", { name: "Oxford Shirt" });
    await waitFor(() => expect(box("Name")).toHaveValue("Oxford Shirt"));
    without(api, "products:edit");
    api.on(`PATCH /api/v1/products/${prod.oxford}`, () =>
      apiError(403, "forbidden"),
    );
    type(box("Name"), "Oxford Shirt 2");
    await advance(autoSaveDelayMs + 100);

    expect(await screen.findByText("Your permissions changed.")).toBeVisible();
    expect(
      screen.getByText(
        "You can no longer edit this product. What you entered is kept until you leave this page.",
      ),
    ).toBeVisible();
    expect(screen.getByRole("status")).toHaveTextContent("Could not save");
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible();
    expect(
      await screen.findByText("You do not have permission to do this."),
    ).toBeVisible();
    expect(box("Name")).toHaveValue("Oxford Shirt 2");
    expect(screen.queryByText(refused)).not.toBeInTheDocument();
    expect(patches(api, prod.oxford)).toHaveLength(1);
    expect(patchBody(api, prod.oxford)["name"]).toBe("Oxford Shirt 2");
  });

  it("keeps the product edit page when the branch stops being the user's", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    renderAt(`/b/BKK/products/${prod.oxford}/edit`);
    await screen.findByRole("heading", { name: "Oxford Shirt" });
    await waitFor(() => expect(box("Name")).toHaveValue("Oxford Shirt"));
    api.state.branches = api.state.branches.filter((b) => b.id !== branch.bkk);
    api.on(`PATCH /api/v1/products/${prod.oxford}`, () =>
      apiError(403, "no access to this branch"),
    );
    type(box("Name"), "Oxford Shirt 2");
    await advance(autoSaveDelayMs + 100);

    expect(
      await screen.findByText(
        "Your access to this branch changed. What you entered is kept until you leave this page.",
      ),
    ).toBeVisible();
    expect(box("Name")).toHaveValue("Oxford Shirt 2");
    expect(screen.getByRole("status")).toHaveTextContent("Could not save");
    expect(
      screen.queryByText("You do not have access to this branch."),
    ).not.toBeInTheDocument();
    expect(screen.queryByText(refused)).not.toBeInTheDocument();
  });

  it("keeps the role editor and its 403 sentence", async () => {
    renderAt("/b/BKK/roles/new");
    await screen.findByRole("heading", { name: "New role" });
    await screen.findByRole("table");
    fireEvent.change(box("Name"), { target: { value: "Kept" } });
    fireEvent.click(screen.getByRole("checkbox", { name: "Stock: List" }));
    without(api, "roles:create");
    api.on("POST /api/v1/roles", () => apiError(403, "forbidden"));
    fireEvent.click(screen.getByRole("button", { name: "Create role" }));

    expect(await screen.findByText("Your permissions changed.")).toBeVisible();
    expect(
      screen.getByText(
        "You can no longer create roles. What you entered is kept until you leave this page.",
      ),
    ).toBeVisible();
    expect(
      await screen.findByText("You do not have permission to change roles."),
    ).toBeVisible();
    expect(box("Name")).toHaveValue("Kept");
    expect(
      (
        screen.getByRole("checkbox", {
          name: "Stock: List",
        }) as HTMLInputElement
      ).checked,
    ).toBe(true);
    expect(screen.queryByText(refused)).not.toBeInTheDocument();
  });

  it("keeps the role edit page too", async () => {
    renderAt(`/b/BKK/roles/${role.stocker}/edit`);
    await screen.findByRole("heading", { name: "Edit role" });
    await waitFor(() => expect(box("Name")).toHaveValue("Stocker"));
    await screen.findByRole("table");
    fireEvent.change(box("Name"), { target: { value: "Stock clerk" } });
    without(api, "roles:edit");
    api.on(`PATCH /api/v1/roles/${role.stocker}`, () =>
      apiError(403, "forbidden"),
    );
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    expect(await screen.findByText("Your permissions changed.")).toBeVisible();
    expect(
      screen.getByText(
        "You can no longer edit this role. What you entered is kept until you leave this page.",
      ),
    ).toBeVisible();
    expect(box("Name")).toHaveValue("Stock clerk");
  });

  it("does not keep a list page: it follows the permissions", async () => {
    // The existing behaviour, here so `keep` is seen to be the only reason a
    // page stays.
    renderAt("/b/BKK/suppliers");
    await screen.findByRole("heading", { name: "Suppliers" });
    without(api, "suppliers:list");
    api.on("GET /api/v1/suppliers", () => apiError(403, "forbidden"));
    fireEvent.click(screen.getByRole("columnheader", { name: "Name" }));
    expect(await screen.findByText(refused)).toBeVisible();
  });
});
