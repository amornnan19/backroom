import { cleanup, fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetSession } from "../../providers/auth-provider";
import { cat, installFakeApi, permissionsOf, prod } from "../../test/fake-api";
import { autoSaveDelayMs } from "./edit";
import {
  advance,
  openSelect,
  pickTreeNode,
  patchBody,
  patches,
  renderAt,
  type,
  type Api,
} from "./test-utils";

// The field-level rule of `cost_price` (spec 5.10) as the form shows it: a
// user without `products:view_cost` has no such field, and the key is never
// sent.

const withoutCost = () =>
  permissionsOf("manager").filter((p) => p !== "products:view_cost");

const box = (name: string) => screen.getByRole("textbox", { name });
const costHint = "Only visible to staff with permission.";
const lostText =
  "You can no longer see or change the cost price; it was left out.";

describe("the cost price of a product form", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    window.confirm = vi.fn(() => true);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("edit", () => {
    async function openEdit() {
      renderAt(`/b/BKK/products/${prod.oxford}/edit`);
      await screen.findByRole("heading", { name: "Oxford Shirt" });
      await waitFor(() => expect(box("Name")).toHaveValue("Oxford Shirt"));
    }

    it("has no Cost price field and no hint without products:view_cost, and the form is not changed by that", async () => {
      api.state.held = withoutCost();
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openEdit();

      expect(
        screen.queryByRole("textbox", { name: "Cost price" }),
      ).not.toBeInTheDocument();
      expect(screen.queryByText(costHint)).not.toBeInTheDocument();
      expect(screen.getByRole("status")).toHaveTextContent("All changes saved");
      // Quiet for longer than the auto-save delay: nothing is sent.
      await advance(autoSaveDelayMs + 500);
      expect(patches(api, prod.oxford)).toHaveLength(0);
    });

    it("saves a change without the cost_price key", async () => {
      api.state.held = withoutCost();
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openEdit();

      type(box("Name"), "Oxford Shirt 2");
      await advance(autoSaveDelayMs + 100);

      await waitFor(() => expect(patches(api, prod.oxford)).toHaveLength(1));
      const body = patchBody(api, prod.oxford);
      expect(body["name"]).toBe("Oxford Shirt 2");
      expect("cost_price" in body).toBe(false);
      await waitFor(() =>
        expect(screen.getByRole("status")).toHaveTextContent(
          "All changes saved",
        ),
      );
      // The answer has no cost price either, and that is still no change.
      await advance(autoSaveDelayMs + 500);
      expect(patches(api, prod.oxford)).toHaveLength(1);
    });

    it("sends the cost price with the permission", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openEdit();
      expect(screen.getByText(costHint)).toBeVisible();

      type(box("Cost price"), "360.00");
      await advance(autoSaveDelayMs + 100);

      await waitFor(() => expect(patches(api, prod.oxford)).toHaveLength(1));
      expect(patchBody(api, prod.oxford)["cost_price"]).toBe(36000);
    });

    it("takes the cost price out after a 422, and the next auto-save carries no key", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      await openEdit();
      type(box("Cost price"), "360.00");
      api.state.held = withoutCost();
      await advance(autoSaveDelayMs + 100);

      // The first save was refused; the permissions are read again.
      await waitFor(() => expect(patches(api, prod.oxford)).toHaveLength(1));
      expect(patchBody(api, prod.oxford)["cost_price"]).toBe(36000);
      expect(await screen.findByText(lostText)).toBeVisible();
      expect(
        screen.queryByRole("textbox", { name: "Cost price" }),
      ).not.toBeInTheDocument();

      type(box("Name"), "Oxford Shirt 2");
      await advance(autoSaveDelayMs + 100);
      await waitFor(() => expect(patches(api, prod.oxford)).toHaveLength(2));
      const body = patchBody(api, prod.oxford, 1);
      expect(body["name"]).toBe("Oxford Shirt 2");
      expect("cost_price" in body).toBe(false);
      await waitFor(() =>
        expect(screen.getByRole("status")).toHaveTextContent(
          "All changes saved",
        ),
      );
      expect(screen.getAllByText(lostText)).toHaveLength(1);
    });
  });

  describe("create", () => {
    async function fill() {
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
    const create = "POST /api/v1/products";
    const submit = () =>
      fireEvent.click(screen.getByRole("button", { name: "Create product" }));

    it("has no Cost price field and sends no cost_price key without products:view_cost", async () => {
      api.state.held = withoutCost();
      await fill();

      expect(
        screen.queryByRole("textbox", { name: "Cost price" }),
      ).not.toBeInTheDocument();
      expect(screen.queryByText(costHint)).not.toBeInTheDocument();
      submit();

      await waitFor(() => expect(api.called(create)).toHaveLength(1));
      const body = api.called(create)[0]!.body as Record<string, unknown>;
      expect("cost_price" in body).toBe(false);
      expect(body["category_id"]).toBe(cat.tops);
      await screen.findByText("Product created.");
    });

    it("sends the cost price, 0 unless typed, with the permission", async () => {
      await fill();
      expect(box("Cost price")).toHaveValue("0.00");
      submit();

      await waitFor(() => expect(api.called(create)).toHaveLength(1));
      expect(
        (api.called(create)[0]!.body as Record<string, unknown>)["cost_price"],
      ).toBe(0);
    });

    it("takes the cost price out after a 422, and the second submit succeeds without it", async () => {
      await fill();
      type(box("Cost price"), "360.00");
      api.state.held = withoutCost();
      submit();

      await waitFor(() => expect(api.called(create)).toHaveLength(1));
      expect(
        (api.called(create)[0]!.body as Record<string, unknown>)["cost_price"],
      ).toBe(36000);
      expect(await screen.findByText(lostText)).toBeVisible();
      expect(
        screen.queryByRole("textbox", { name: "Cost price" }),
      ).not.toBeInTheDocument();
      expect(box("Name")).toHaveValue("Polo Shirt");

      submit();
      await waitFor(() => expect(api.called(create)).toHaveLength(2));
      const body = api.called(create)[1]!.body as Record<string, unknown>;
      expect("cost_price" in body).toBe(false);
      await screen.findByText("Product created.");
    });
  });
});
