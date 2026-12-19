import {
  act,
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetSession } from "../../providers/auth-provider";
import {
  apiError,
  cat,
  installFakeApi,
  prod,
  variantId,
} from "../../test/fake-api";
import { autoSaveDelayMs } from "./edit";
import {
  advance,
  location,
  openSelect,
  pickOption,
  pickTreeNode,
  patchBody,
  patches,
  renderAt,
  type,
  type Api,
} from "./test-utils";

// The oxford shirt has two variants, both with stock or order history; the
// belt's are free to remove.
const oxford = prod.oxford;
const key = (id: string) => `PATCH /api/v1/products/${id}`;

async function openEdit(api: Api, id: string = oxford) {
  const name = api.state.products.find((row) => row.id === id)!.name;
  renderAt(`/products/${id}/edit`);
  await screen.findByRole("heading", { name });
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(name),
  );
  return api;
}

const box = (name: string) => screen.getByRole("textbox", { name });
const state = () => screen.getByRole("status").textContent;
const saveNow = () =>
  fireEvent.click(screen.getByRole("button", { name: /^Save now/ }));

// Moves the clock to just before the save, and then past it.
async function quiet() {
  await advance(autoSaveDelayMs + 100);
}

describe("edit product", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    window.confirm = vi.fn(() => true);
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("loading", () => {
    it("fills the form with the product, its variants and its amounts in baht", async () => {
      await openEdit(api);

      expect(box("Name")).toHaveValue("Oxford Shirt");
      expect(box("SKU")).toHaveValue("SHIRT-OXFORD");
      expect(box("Price")).toHaveValue("790.00");
      expect(box("Cost price")).toHaveValue("350.00");
      const category = screen.getByRole("combobox", { name: "Category" });
      expect(
        within(category.closest(".ant-select") as HTMLElement).getByTitle(
          "Tops",
        ),
      ).toBeInTheDocument();
      const status = screen.getByRole("combobox", { name: "Status" });
      expect(
        within(status.closest(".ant-select") as HTMLElement).getByTitle(
          "Active",
        ),
      ).toBeInTheDocument();
      // By SKU: L before M.
      expect(box("Variant 1 SKU")).toHaveValue("SHIRT-OXFORD-L");
      expect(box("Variant 1 name")).toHaveValue("Oxford Shirt L");
      expect(box("Variant 1 price difference")).toHaveValue("20.00");
      expect(box("Variant 2 SKU")).toHaveValue("SHIRT-OXFORD-M");
      expect(box("Variant 2 price difference")).toHaveValue("0.00");
      expect(screen.getByLabelText("Variant 1 sells for")).toHaveTextContent(
        "฿810.00",
      );
      expect(screen.getByLabelText("Variant 2 sells for")).toHaveTextContent(
        "฿790.00",
      );
      expect(state()).toBe("All changes saved");
      expect(
        screen.getByRole("button", { name: "Save now" }),
      ).toBeInTheDocument();
    });

    it("prefills an amount with separators and no baht sign", async () => {
      api.state.products.find((row) => row.id === oxford)!.price = 129050;
      await openEdit(api);

      expect(box("Price")).toHaveValue("1,290.50");
    });

    it("opens a stored product whose name the form would call blank", async () => {
      // A zero-width no-break space is not white space to the API, so it
      // stored it; `trim` in the browser removes it.
      api.state.products.find((row) => row.id === oxford)!.name = "\uFEFF";
      renderAt(`/products/${oxford}/edit`);

      await screen.findByRole("button", { name: "Save now" });
      expect(box("Name")).toHaveValue("\uFEFF");
      saveNow();
      expect(await screen.findByText("Name is required.")).toBeInTheDocument();
      expect(patches(api, oxford)).toHaveLength(0);
    });

    it("shows a skeleton while the product loads", async () => {
      const release = api.hold(`GET /api/v1/products/${oxford}`);
      renderAt(`/products/${oxford}/edit`);

      await waitFor(() =>
        expect(document.querySelector(".ant-skeleton")).not.toBeNull(),
      );
      expect(screen.queryByRole("textbox", { name: "Name" })).toBeNull();
      release();
      await screen.findByRole("heading", { name: "Oxford Shirt" });
    });

    it("says the product no longer exists, with a way back", async () => {
      renderAt(`/products/${prod.missing}/edit`);

      expect(
        await screen.findByText("This product no longer exists."),
      ).toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "Back to products" }),
      ).toHaveAttribute("href", "/b/BKK/products");
    });

    it("says the product could not be loaded, and loads it on Retry", async () => {
      api.on(`GET /api/v1/products/${oxford}`, () =>
        apiError(503, "server busy"),
      );
      renderAt(`/products/${oxford}/edit`);

      expect(
        await screen.findByText("Could not load this product."),
      ).toBeInTheDocument();
      api.off(`GET /api/v1/products/${oxford}`);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      await screen.findByRole("heading", { name: "Oxford Shirt" });
    });
  });

  describe("auto-save", () => {
    it("sends only the changed field and the version, after 1.5 s of quiet and not before", async () => {
      await openEdit(api);

      type(box("Name"), "Oxford Shirt Blue");
      expect(state()).toBe("Unsaved changes");
      await advance(autoSaveDelayMs - 100);
      expect(patches(api, oxford)).toHaveLength(0);
      await advance(200);

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        name: "Oxford Shirt Blue",
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      expect(api.state.products.find((row) => row.id === oxford)!.name).toBe(
        "Oxford Shirt Blue",
      );
      // The title shows the saved name.
      expect(
        screen.getByRole("heading", { name: "Oxford Shirt Blue" }),
      ).toBeInTheDocument();
    });

    it("waits for the last change: each change starts the time again", async () => {
      await openEdit(api);

      type(box("Name"), "A");
      await advance(1000);
      type(box("Name"), "AB");
      await advance(1000);
      expect(patches(api, oxford)).toHaveLength(0);
      await advance(700);

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({ version: 1, name: "AB" });
    });

    it("sends amounts as satang and a category and status as they are", async () => {
      await openEdit(api);

      type(box("Price"), "1,290.50");
      type(box("Cost price"), "0.1");
      openSelect(screen.getByRole("combobox", { name: "Category" }));
      await pickTreeNode("Bags");
      openSelect(screen.getByRole("combobox", { name: "Status" }));
      await pickOption("Archived");
      await quiet();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        price: 129050,
        cost_price: 10,
        category_id: cat.bags,
        status: "archived",
      });
    });

    it("does not send when the change is undone before the time is up", async () => {
      await openEdit(api);

      type(box("Name"), "Different");
      await advance(500);
      type(box("Name"), "Oxford Shirt");
      expect(state()).toBe("All changes saved");
      await advance(5000);

      expect(patches(api, oxford)).toHaveLength(0);
    });

    it("does not save a form that is not valid, and says so", async () => {
      await openEdit(api);

      type(box("Name"), "");
      await advance(5000);

      expect(patches(api, oxford)).toHaveLength(0);
      expect(state()).toBe("Unsaved changes");
      expect(
        within(box("Name").closest(".ant-form-item") as HTMLElement).getByText(
          "Name is required.",
        ),
      ).toBeInTheDocument();
      // Fixing it saves.
      type(box("Name"), "Back");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
    });

    it("sends the version from each response with the next save", async () => {
      await openEdit(api);

      type(box("Name"), "One");
      await quiet();
      await waitFor(() => expect(state()).toBe("All changes saved"));
      type(box("SKU"), "second-sku");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));

      expect(patchBody(api, oxford, 0)).toEqual({ version: 1, name: "One" });
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 2,
        sku: "SECOND-SKU",
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("sends a change made while a save is in flight afterwards, once, with the new version", async () => {
      await openEdit(api);
      const release = api.hold(key(oxford));

      type(box("Name"), "First");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(state()).toBe("Saving…");
      // While the first is on its way: another change, and the time passes.
      type(box("Cost price"), "400");
      await quiet();
      await advance(2000);
      expect(patches(api, oxford)).toHaveLength(1);

      release();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 0)).toEqual({ version: 1, name: "First" });
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 2,
        cost_price: 40000,
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(2);
    });

    it("does not send a queued change once the page has been left", async () => {
      await openEdit(api);
      const release = api.hold(key(oxford));

      type(box("Name"), "First");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      type(box("Cost price"), "400");
      await quiet();
      expect(patches(api, oxford)).toHaveLength(1);

      cleanup();
      release();
      await advance(5000);

      expect(patches(api, oxford)).toHaveLength(1);
    });

    it("sends a change made in flight once even when its time is not up yet", async () => {
      await openEdit(api);
      const release = api.hold(key(oxford));

      type(box("Name"), "First");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      type(box("Cost price"), "400");
      release();
      await waitFor(() => expect(state()).toBe("Unsaved changes"));
      await quiet();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 2,
        cost_price: 40000,
      });
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(2);
    });

    it("Save now sends at once", async () => {
      await openEdit(api);

      type(box("Name"), "Now");
      saveNow();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({ version: 1, name: "Now" });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      // The timer that was running sends nothing more.
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(1);
    });

    it("Save now on a form with errors takes the user to the first one", async () => {
      await openEdit(api);
      type(box("Name"), "");
      type(box("SKU"), "a b");

      saveNow();

      await waitFor(() => expect(box("Name")).toHaveFocus());
      expect(patches(api, oxford)).toHaveLength(0);
    });

    it("Save now with nothing to save sends nothing", async () => {
      await openEdit(api);

      saveNow();
      await advance(100);

      expect(patches(api, oxford)).toHaveLength(0);
      expect(state()).toBe("All changes saved");
    });
  });

  describe("variants", () => {
    it("sends the whole array with ids when one variant changes", async () => {
      await openEdit(api);

      type(box("Variant 2 name"), "Oxford Shirt Medium");
      await quiet();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        variants: [
          {
            id: variantId(4),
            sku: "SHIRT-OXFORD-L",
            name: "Oxford Shirt L",
            price_delta: 2000,
          },
          {
            id: variantId(5),
            sku: "SHIRT-OXFORD-M",
            name: "Oxford Shirt Medium",
            price_delta: 0,
          },
        ],
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("sends a new variant without an id, and does not send it again once it has one", async () => {
      await openEdit(api);

      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));
      type(box("Variant 3 SKU"), "shirt-oxford-xl");
      type(box("Variant 3 name"), "Oxford Shirt XL");
      type(box("Variant 3 price difference"), "50");
      await quiet();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        variants: [
          {
            id: variantId(4),
            sku: "SHIRT-OXFORD-L",
            name: "Oxford Shirt L",
            price_delta: 2000,
          },
          {
            id: variantId(5),
            sku: "SHIRT-OXFORD-M",
            name: "Oxford Shirt M",
            price_delta: 0,
          },
          {
            sku: "SHIRT-OXFORD-XL",
            name: "Oxford Shirt XL",
            price_delta: 5000,
          },
        ],
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      // Another change: the new row goes with the id the server gave it.
      type(box("Name"), "Oxford Shirt 2");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 2,
        name: "Oxford Shirt 2",
      });
      expect(
        api.state.products.find((row) => row.id === oxford)!.variants,
      ).toHaveLength(3);
      await advance(3000);
      expect(patches(api, oxford)).toHaveLength(2);
    });

    it("saves a removed variant that has no history", async () => {
      await openEdit(api, prod.belt);
      expect(box("Variant 1 SKU")).toHaveValue("BELT-LEATHER-BLK");

      fireEvent.click(screen.getByRole("button", { name: "Remove variant 1" }));
      await quiet();

      await waitFor(() => expect(patches(api, prod.belt)).toHaveLength(1));
      expect(patchBody(api, prod.belt)).toEqual({
        version: 1,
        variants: [
          {
            id: variantId(12),
            sku: "BELT-LEATHER-BRN",
            name: "Leather Belt Brown",
            price_delta: 0,
          },
        ],
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      expect(
        api.state.products.find((row) => row.id === prod.belt)!.variants,
      ).toHaveLength(1);
    });

    it("says a variant with history cannot be removed, puts the row back and goes on saving", async () => {
      await openEdit(api);

      fireEvent.click(screen.getByRole("button", { name: "Remove variant 1" }));
      expect(screen.queryByDisplayValue("SHIRT-OXFORD-L")).toBeNull();
      await quiet();

      expect(
        await screen.findByText(
          "A variant with stock or order history cannot be removed.",
        ),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(box("Variant 1 SKU")).toHaveValue("SHIRT-OXFORD-L"),
      );
      expect(box("Variant 1 price difference")).toHaveValue("20.00");
      expect(box("Variant 2 SKU")).toHaveValue("SHIRT-OXFORD-M");
      expect(
        screen.queryByText("This product was changed by someone else."),
      ).toBeNull();
      await waitFor(() => expect(state()).toBe("All changes saved"));
      expect(patches(api, oxford)).toHaveLength(1);

      // Auto-save continues.
      type(box("Name"), "Still saving");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 1,
        name: "Still saving",
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("puts back only the variants the failed request removed", async () => {
      await openEdit(api, prod.tshirt);
      const release = api.hold(key(prod.tshirt));

      // L is removed and sent; M is removed while that is on its way.
      fireEvent.click(screen.getByRole("button", { name: "Remove variant 1" }));
      await quiet();
      await waitFor(() => expect(patches(api, prod.tshirt)).toHaveLength(1));
      fireEvent.click(screen.getByRole("button", { name: "Remove variant 1" }));
      expect(screen.queryByDisplayValue("TSHIRT-BASIC-M")).toBeNull();
      release();

      expect(
        await screen.findByText(
          "A variant with stock or order history cannot be removed.",
        ),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(box("Variant 1 SKU")).toHaveValue("TSHIRT-BASIC-L"),
      );
      expect(box("Variant 2 SKU")).toHaveValue("TSHIRT-BASIC-S");
      expect(screen.queryByDisplayValue("TSHIRT-BASIC-M")).toBeNull();

      // The removal of M is the next save's.
      await quiet();
      await waitFor(() => expect(patches(api, prod.tshirt)).toHaveLength(2));
      expect(
        (patchBody(api, prod.tshirt, 1).variants as { sku: string }[]).map(
          (variant) => variant.sku,
        ),
      ).toEqual(["TSHIRT-BASIC-L", "TSHIRT-BASIC-S"]);
    });

    it("shows what a variant sells for, and refuses a negative price", async () => {
      await openEdit(api);

      type(box("Variant 1 price difference"), "-800");

      const row = within(screen.getByRole("group", { name: "Variant 1" }));
      expect(
        await row.findByText("This would make the variant price negative."),
      ).toBeInTheDocument();
      expect(state()).toBe("Unsaved changes");
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(0);
    });

    it("puts a 422 on a variant's SKU on its row", async () => {
      await openEdit(api);

      type(box("Variant 2 SKU"), "tshirt-basic-s");
      await quiet();

      const row = within(screen.getByRole("group", { name: "Variant 2" }));
      expect(await row.findByText("Already exists.")).toBeInTheDocument();
      expect(state()).toMatch(/^Could not save/);
      // The same values are not sent again by themselves.
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(1);
    });
  });

  describe("conflict", () => {
    async function conflict() {
      await openEdit(api);
      // Someone else saved the product.
      const row = api.state.products.find((item) => item.id === oxford)!;
      row.version = 2;
      row.name = "Oxford Shirt (theirs)";
      type(box("Name"), "Mine");
      await quiet();
      await screen.findByText("This product was changed by someone else.");
      return row;
    }

    it("stops saving and says so, with Reload", async () => {
      await conflict();

      expect(
        screen.getByText(
          "Reload to see the latest version. Your unsaved changes will be lost.",
        ),
      ).toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: "Reload" }),
      ).toBeInTheDocument();
      expect(state()).toBe("Could not save");
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
      expect(patches(api, oxford)).toHaveLength(1);

      // More typing is not sent.
      type(box("Name"), "Mine, more");
      type(box("SKU"), "other-sku");
      await advance(6000);
      saveNow();
      await advance(100);
      expect(patches(api, oxford)).toHaveLength(1);
      expect(box("Name")).toHaveValue("Mine, more");
    });

    it("disables Save now and says to reload first", async () => {
      await conflict();

      const button = screen.getByRole("button", { name: /Save now/ });
      expect(button).toBeDisabled();
      expect(button).toHaveTextContent("Reload first");
      saveNow();
      await advance(100);
      expect(patches(api, oxford)).toHaveLength(1);
    });

    it("refills the form from the server on Reload, and saves with the new version", async () => {
      await conflict();

      fireEvent.click(screen.getByRole("button", { name: "Reload" }));

      await waitFor(() =>
        expect(box("Name")).toHaveValue("Oxford Shirt (theirs)"),
      );
      expect(
        screen.queryByText("This product was changed by someone else."),
      ).toBeNull();
      expect(state()).toBe("All changes saved");
      expect(
        screen.getByRole("heading", { name: "Oxford Shirt (theirs)" }),
      ).toBeInTheDocument();

      type(box("Name"), "Oxford Shirt (theirs) and mine");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 2,
        name: "Oxford Shirt (theirs) and mine",
      });
    });

    it("keeps the conflict when the reload fails", async () => {
      await conflict();
      api.on(`GET /api/v1/products/${oxford}`, () =>
        apiError(503, "server busy"),
      );

      fireEvent.click(screen.getByRole("button", { name: "Reload" }));

      expect(
        await screen.findByText("The server is busy. Try again in a moment."),
      ).toBeInTheDocument();
      expect(
        screen.getByText("This product was changed by someone else."),
      ).toBeInTheDocument();
      expect(box("Name")).toHaveValue("Mine");
    });

    it("says the product is gone when the reload finds nothing", async () => {
      await conflict();
      api.state.products = api.state.products.filter(
        (row) => row.id !== oxford,
      );

      fireEvent.click(screen.getByRole("button", { name: "Reload" }));

      expect(
        await screen.findByText("This product no longer exists."),
      ).toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "Back to products" }),
      ).toBeInTheDocument();
    });
  });

  describe("failures", () => {
    it("says it could not save, and sends again on Retry", async () => {
      await openEdit(api);
      api.on(key(oxford), () => apiError(500, "internal server error"));
      type(box("Name"), "Unlucky");
      await quiet();

      expect(
        await screen.findByText("Could not save the product. Try again."),
      ).toBeInTheDocument();
      expect(state()).toContain("Could not save");
      // The same values are not sent again by themselves.
      await advance(6000);
      expect(patches(api, oxford)).toHaveLength(1);

      api.off(key(oxford));
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      expect(patchBody(api, oxford, 1)).toEqual({
        version: 1,
        name: "Unlucky",
      });
      await waitFor(() => expect(state()).toBe("All changes saved"));
      expect(
        screen.queryByText("Could not save the product. Try again."),
      ).toBeNull();
    });

    it("tries again after the next change", async () => {
      await openEdit(api);
      api.on(key(oxford), () => apiError(500, "internal server error"));
      type(box("Name"), "Unlucky");
      await quiet();
      await screen.findByText("Could not save the product. Try again.");

      api.off(key(oxford));
      type(box("Name"), "Lucky");
      await quiet();

      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("says the server cannot be reached and keeps the input", async () => {
      await openEdit(api);
      api.on(key(oxford), () => {
        throw new TypeError("Failed to fetch");
      });
      type(box("Name"), "Offline");
      await quiet();

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
      expect(state()).toContain("Could not save");
      expect(box("Name")).toHaveValue("Offline");
    });

    it("shows the API's message for a 403", async () => {
      await openEdit(api);
      api.on(key(oxford), () => apiError(403, "forbidden"));
      type(box("Name"), "Nope");
      await quiet();

      expect(
        await screen.findByText("You do not have permission to do this."),
      ).toBeInTheDocument();
      expect(state()).toContain("Could not save");
    });

    it("puts a duplicate SKU on its field and does not send the same value again", async () => {
      await openEdit(api);

      type(box("SKU"), "tshirt-basic");
      await quiet();

      const field = within(box("SKU").closest(".ant-form-item") as HTMLElement);
      expect(await field.findByText("Already exists.")).toBeInTheDocument();
      expect(state()).toMatch(/^Could not save/);
      await advance(6000);
      expect(patches(api, oxford)).toHaveLength(1);

      type(box("SKU"), "shirt-oxford-2");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(2));
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("disables Save now when the product is gone", async () => {
      await openEdit(api);
      api.state.products = api.state.products.filter(
        (row) => row.id !== oxford,
      );
      type(box("Name"), "Too late");
      await quiet();
      await screen.findByText("This product no longer exists.");

      const button = screen.getByRole("button", { name: /Save now/ });
      expect(button).toBeDisabled();
      expect(button).toHaveTextContent("Product no longer exists");
    });

    it("says the product is gone when it is deleted meanwhile, and stops saving", async () => {
      await openEdit(api);
      api.state.products = api.state.products.filter(
        (row) => row.id !== oxford,
      );

      type(box("Name"), "Too late");
      await quiet();

      expect(
        await screen.findByText("This product no longer exists."),
      ).toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "Back to products" }),
      ).toBeInTheDocument();
      expect(box("Name")).toHaveValue("Too late");
      type(box("Name"), "Too late again");
      await advance(5000);
      expect(patches(api, oxford)).toHaveLength(1);
    });

    it("ends at the login page when a save answers 401", async () => {
      await openEdit(api);
      api.on(key(oxford), () => apiError(401, "authentication required"));
      type(box("Name"), "Expired");
      await quiet();

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.confirm).not.toHaveBeenCalled();
      expect(location()).toMatch(
        new RegExp(
          `^/login\\?reason=expired&to=%2Fb%2FBKK%2Fproducts%2F${oxford}%2Fedit`,
        ),
      );
    });

    it("ends at the login page even when the user would refuse to leave", async () => {
      await openEdit(api);
      // A "no" to a prompt would drop the navigation to the login page.
      vi.mocked(window.confirm).mockReturnValue(false);
      api.on(key(oxford), () => apiError(401, "authentication required"));
      type(box("Name"), "Expired");
      await quiet();

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.confirm).not.toHaveBeenCalled();
      expect(location()).toMatch(/^\/login\?reason=expired&to=/);
    });

    it("ends at the login page when Reload answers 401", async () => {
      await openEdit(api);
      const row = api.state.products.find((item) => item.id === oxford)!;
      row.version = 2;
      type(box("Name"), "Mine");
      await quiet();
      await screen.findByText("This product was changed by someone else.");
      vi.mocked(window.confirm).mockReturnValue(false);
      api.on(`GET /api/v1/products/${oxford}`, () =>
        apiError(401, "authentication required"),
      );

      fireEvent.click(screen.getByRole("button", { name: "Reload" }));

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.confirm).not.toHaveBeenCalled();
      expect(location()).toMatch(/^\/login\?reason=expired&to=/);
    });
  });

  describe("leaving", () => {
    const leave = () =>
      fireEvent.click(screen.getByRole("link", { name: "Suppliers" }));

    it("asks before leaving with unsaved changes", async () => {
      await openEdit(api);
      type(box("Name"), "Unsaved");
      vi.mocked(window.confirm).mockReturnValue(false);

      leave();

      expect(window.confirm).toHaveBeenCalledTimes(1);
      expect(location()).toBe(`/b/BKK/products/${oxford}/edit`);
      expect(box("Name")).toHaveValue("Unsaved");
    });

    it("leaves on a yes", async () => {
      await openEdit(api);
      type(box("Name"), "Unsaved");

      leave();

      await screen.findByRole("heading", { name: "Suppliers" });
      expect(window.confirm).toHaveBeenCalledTimes(1);
    });

    it("asks while a save is in flight", async () => {
      await openEdit(api);
      const release = api.hold(key(oxford));
      type(box("Name"), "In flight");
      await quiet();
      await waitFor(() => expect(patches(api, oxford)).toHaveLength(1));
      vi.mocked(window.confirm).mockReturnValue(false);

      leave();

      expect(window.confirm).toHaveBeenCalledTimes(1);
      release();
      await waitFor(() => expect(state()).toBe("All changes saved"));
    });

    it("does not ask when everything is saved", async () => {
      await openEdit(api);

      leave();

      await screen.findByRole("heading", { name: "Suppliers" });
      expect(window.confirm).not.toHaveBeenCalled();
    });

    it("does not ask after the changes were saved", async () => {
      await openEdit(api);
      type(box("Name"), "Saved");
      await quiet();
      await waitFor(() => expect(state()).toBe("All changes saved"));

      leave();

      await screen.findByRole("heading", { name: "Suppliers" });
      expect(window.confirm).not.toHaveBeenCalled();
    });

    it("asks while a conflict keeps changes from being saved", async () => {
      await openEdit(api);
      api.state.products.find((row) => row.id === oxford)!.version = 5;
      type(box("Name"), "Mine");
      await quiet();
      await screen.findByText("This product was changed by someone else.");

      leave();

      expect(window.confirm).toHaveBeenCalledTimes(1);
    });

    it("asks the browser before the page is closed or reloaded, only while there is something unsaved", async () => {
      await openEdit(api);
      const closing = () => {
        const event = new Event("beforeunload", { cancelable: true });
        act(() => {
          window.dispatchEvent(event);
        });
        return event.defaultPrevented;
      };
      expect(closing()).toBe(false);

      type(box("Name"), "Unsaved");
      expect(closing()).toBe(true);

      await quiet();
      await waitFor(() => expect(state()).toBe("All changes saved"));
      await waitFor(() => expect(closing()).toBe(false));
    });
  });
});
