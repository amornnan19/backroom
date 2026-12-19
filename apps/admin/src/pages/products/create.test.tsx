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
import { apiError, cat, installFakeApi } from "../../test/fake-api";
import {
  location,
  openSelect,
  pickOption,
  pickTreeNode,
  renderAt,
  type,
  type Api,
} from "./test-utils";

const create = "POST /api/v1/products";

async function openCreate(api: Api) {
  renderAt("/products/new");
  await screen.findByRole("heading", { name: "New product" });
  return api;
}

const box = (name: string) => screen.getByRole("textbox", { name });

async function chooseCategory(name: string) {
  openSelect(screen.getByRole("combobox", { name: "Category" }));
  await pickTreeNode(name);
}

// A valid form: one variant.
async function fillValid() {
  type(box("Name"), "Polo Shirt");
  type(box("SKU"), "polo-1");
  await chooseCategory("Tops");
  type(box("Price"), "1,290.50");
  type(box("Variant 1 SKU"), "polo-1-m");
  type(box("Variant 1 name"), "Polo Shirt M");
}

// The form item around an input, to look for its message.
const fieldOf = (input: HTMLElement) =>
  input.closest(".ant-form-item") as HTMLElement;

const submit = () =>
  fireEvent.click(screen.getByRole("button", { name: "Create product" }));

const body = (api: Api) =>
  api.called(create)[0]?.body as Record<string, unknown>;

describe("new product", () => {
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

  it("shows the fields in their sections, with their hints", async () => {
    await openCreate(api);

    for (const heading of ["Details", "Pricing", "Variants"]) {
      expect(
        screen.getByRole("heading", { name: heading }),
      ).toBeInTheDocument();
    }
    expect(
      screen.getByText("Letters, digits and hyphens."),
    ).toBeInTheDocument();
    expect(
      screen.getByText("Only visible to staff with permission."),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        "Added to the product price. Use a negative amount for a cheaper variant.",
      ),
    ).toBeInTheDocument();
    expect(box("Cost price")).toHaveValue("0.00");
    expect(box("Price")).toHaveAttribute("inputmode", "decimal");
    expect(box("Cost price")).toHaveAttribute("inputmode", "decimal");
    // Draft is the status of a new product.
    expect(
      within(
        screen
          .getByRole("combobox", { name: "Status" })
          .closest(".ant-select")!,
      ).getByTitle("Draft"),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel" })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Create product" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("group", { name: "Variant 1" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add variant" })).toBeEnabled();
  });

  it("offers every category, searchable by name", async () => {
    await openCreate(api);

    openSelect(screen.getByRole("combobox", { name: "Category" }));
    await waitFor(() =>
      expect(document.querySelectorAll(".ant-select-tree-title")).toHaveLength(
        7,
      ),
    );
    expect(
      [...document.querySelectorAll(".ant-select-tree-title")].map(
        (el) => el.textContent,
      ),
    ).toEqual([
      "Clothing",
      "Tops",
      "T-Shirts",
      "Bottoms",
      "Accessories",
      "Bags",
      "Hats",
    ]);
    type(screen.getByRole("combobox", { name: "Category" }), "hat");
    await waitFor(() =>
      expect(
        [...document.querySelectorAll(".ant-select-tree-title")].map(
          (el) => el.textContent,
        ),
      ).toEqual(["Accessories", "Hats"]),
    );
  });

  it("upper-cases a SKU as it is typed", async () => {
    await openCreate(api);

    type(box("SKU"), "polo-red");
    type(box("Variant 1 SKU"), "polo-red-m");

    expect(box("SKU")).toHaveValue("POLO-RED");
    expect(box("Variant 1 SKU")).toHaveValue("POLO-RED-M");
  });

  describe("validation", () => {
    it("says what is missing, and does not send", async () => {
      await openCreate(api);

      submit();

      expect(
        await within(fieldOf(box("Name"))).findByText("Name is required."),
      ).toBeInTheDocument();
      expect(
        within(fieldOf(box("SKU"))).getByText("SKU is required."),
      ).toBeInTheDocument();
      expect(screen.getByText("Category is required.")).toBeInTheDocument();
      expect(
        within(fieldOf(box("Price"))).getByText(
          "Enter an amount like 1290.00.",
        ),
      ).toBeInTheDocument();
      // The variant's SKU and name too.
      const row = within(screen.getByRole("group", { name: "Variant 1" }));
      expect(row.getByText("SKU is required.")).toBeInTheDocument();
      expect(row.getByText("Name is required.")).toBeInTheDocument();
      expect(api.called(create)).toHaveLength(0);
      // The first field with an error takes focus.
      await waitFor(() => expect(box("Name")).toHaveFocus());
    });

    it("does not show a message for a field the user has not reached", async () => {
      await openCreate(api);

      type(box("Name"), "x");

      expect(screen.queryByText("SKU is required.")).toBeNull();
      expect(screen.queryByText("Category is required.")).toBeNull();
    });

    it("shows a message as the field is left wrong, and takes it away when fixed", async () => {
      await openCreate(api);

      type(box("SKU"), "a b");
      expect(
        await screen.findByText(
          "SKU may contain only letters, digits and hyphens.",
        ),
      ).toBeInTheDocument();
      type(box("SKU"), "ab");
      await waitFor(() =>
        expect(
          screen.queryByText(
            "SKU may contain only letters, digits and hyphens.",
          ),
        ).toBeNull(),
      );
    });

    it("checks the amounts", async () => {
      await openCreate(api);

      type(box("Price"), "12.345");
      expect(
        await screen.findByText("Enter an amount like 1290.00."),
      ).toBeInTheDocument();
      type(box("Price"), "-5");
      expect(
        await screen.findByText("Price cannot be negative."),
      ).toBeInTheDocument();
      type(box("Price"), "1,5");
      expect(
        await screen.findByText("Enter an amount like 1290.00."),
      ).toBeInTheDocument();
      type(box("Price"), "100");
      await waitFor(() =>
        expect(screen.queryByText("Enter an amount like 1290.00.")).toBeNull(),
      );
      type(box("Variant 1 price difference"), "-100.01");
      expect(
        await screen.findByText("This would make the variant price negative."),
      ).toBeInTheDocument();
      type(box("Variant 1 price difference"), "-100");
      await waitFor(() =>
        expect(
          screen.queryByText("This would make the variant price negative."),
        ).toBeNull(),
      );
    });

    it("says a lowered price would make a variant price negative", async () => {
      await openCreate(api);
      type(box("Price"), "100");
      type(box("Variant 1 price difference"), "-100");
      expect(
        screen.queryByText("This would make the variant price negative."),
      ).toBeNull();

      type(box("Price"), "99");

      expect(
        await screen.findByText("This would make the variant price negative."),
      ).toBeInTheDocument();
    });

    it("says when a variant SKU is used twice", async () => {
      await openCreate(api);
      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));
      type(box("Variant 1 SKU"), "dup-1");
      type(box("Variant 2 SKU"), "dup-1");

      const second = within(screen.getByRole("group", { name: "Variant 2" }));
      expect(
        await second.findByText("This SKU is used twice."),
      ).toBeInTheDocument();
      expect(
        within(screen.getByRole("group", { name: "Variant 1" })).queryByText(
          "This SKU is used twice.",
        ),
      ).toBeNull();
      // Upper and lower case are the same SKU.
      type(box("Variant 2 SKU"), "DUP-2");
      await waitFor(() =>
        expect(screen.queryByText("This SKU is used twice.")).toBeNull(),
      );
    });
  });

  describe("variants", () => {
    it("adds and removes rows, and keeps one", async () => {
      await openCreate(api);
      const remove = (n: number) =>
        screen.getByRole("button", { name: `Remove variant ${n}` });

      // One row: it cannot be removed, and the page says why.
      expect(remove(1)).toBeDisabled();
      expect(
        screen.getByText("A product needs at least one variant."),
      ).toBeInTheDocument();

      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));
      expect(
        screen.getAllByRole("group", { name: /^Variant \d/ }),
      ).toHaveLength(2);
      expect(remove(1)).toBeEnabled();
      expect(
        screen.queryByText("A product needs at least one variant."),
      ).toBeNull();

      type(box("Variant 2 SKU"), "second");
      fireEvent.click(remove(1));
      await waitFor(() =>
        expect(
          screen.getAllByRole("group", { name: /^Variant \d/ }),
        ).toHaveLength(1),
      );
      // The row that is left is the second one, now the first.
      expect(box("Variant 1 SKU")).toHaveValue("SECOND");
      expect(remove(1)).toBeDisabled();
      expect(
        screen.getByText("A product needs at least one variant."),
      ).toBeInTheDocument();
    });

    it("stops at 50 variants and says why", async () => {
      await openCreate(api);
      const add = screen.getByRole("button", { name: "Add variant" });
      // One batch: a click of its own redraws every row, and forty-nine of
      // those took twelve seconds here and timed out on a busy machine.
      act(() => {
        for (let i = 1; i < 50; i++) {
          add.click();
        }
      });

      // Fifty rows of fields are slow to draw on a busy machine.
      await waitFor(
        () =>
          expect(
            screen.getAllByRole("group", { name: /^Variant \d/ }),
          ).toHaveLength(50),
        { timeout: 10_000 },
      );
      expect(add).toBeDisabled();
      expect(
        screen.getByText("A product can have at most 50 variants."),
      ).toBeInTheDocument();
    }, 20_000);

    it("shows what each variant sells for", async () => {
      await openCreate(api);
      type(box("Price"), "1,290");
      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));

      expect(screen.getByLabelText("Variant 1 sells for")).toHaveTextContent(
        "฿1,290.00",
      );
      type(box("Variant 2 price difference"), "-100.50");
      expect(screen.getByLabelText("Variant 2 sells for")).toHaveTextContent(
        "฿1,189.50",
      );
      type(box("Variant 2 price difference"), "abc");
      expect(screen.getByLabelText("Variant 2 sells for")).toHaveTextContent(
        "–",
      );
      type(box("Price"), "");
      expect(screen.getByLabelText("Variant 1 sells for")).toHaveTextContent(
        "–",
      );
    });
  });

  describe("saving", () => {
    it("sends baht as satang and goes to the edit page", async () => {
      await openCreate(api);
      await fillValid();
      type(box("Cost price"), "500");
      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));
      type(box("Variant 2 SKU"), "polo-1-l");
      type(box("Variant 2 name"), "Polo Shirt L");
      type(box("Variant 2 price difference"), "-100");
      openSelect(screen.getByRole("combobox", { name: "Status" }));
      await pickOption("Active");

      submit();

      await waitFor(() => expect(api.called(create)).toHaveLength(1));
      expect(body(api)).toEqual({
        sku: "POLO-1",
        name: "Polo Shirt",
        category_id: cat.tops,
        status: "active",
        price: 129050,
        cost_price: 50000,
        variants: [
          { sku: "POLO-1-M", name: "Polo Shirt M", price_delta: 0 },
          { sku: "POLO-1-L", name: "Polo Shirt L", price_delta: -10000 },
        ],
      });
      expect(await screen.findByText("Product created.")).toBeInTheDocument();
      await screen.findByRole("heading", { name: "Polo Shirt" });
      expect(location()).toMatch(/^\/b\/BKK\/products\/[0-9a-f-]{36}\/edit$/);
      expect(api.state.products.at(-1)!.name).toBe("Polo Shirt");
      // No question was asked on the way out of a form that was saved.
      expect(window.confirm).not.toHaveBeenCalled();
    });

    it("sends exact satang for amounts floating point gets wrong", async () => {
      await openCreate(api);
      await fillValid();
      type(box("Price"), "19.99");
      type(box("Cost price"), "1.15");

      submit();

      await waitFor(() => expect(api.called(create)).toHaveLength(1));
      expect(body(api)["price"]).toBe(1999);
      expect(body(api)["cost_price"]).toBe(115);
    });

    it("puts a duplicate SKU on the SKU field", async () => {
      await openCreate(api);
      await fillValid();
      type(box("SKU"), "tshirt-basic");

      submit();

      expect(await screen.findByText("Already exists.")).toBeInTheDocument();
      expect(box("SKU")).toHaveAttribute("aria-invalid", "true");
      expect(location()).toBe("/b/BKK/products/new");
      // The user's input is kept.
      expect(box("Name")).toHaveValue("Polo Shirt");
      // Changing the SKU takes the message away.
      type(box("SKU"), "tshirt-basic-2");
      await waitFor(() =>
        expect(screen.queryByText("Already exists.")).toBeNull(),
      );
    });

    it("puts a 422 on variants.1.sku on the second row", async () => {
      await openCreate(api);
      await fillValid();
      fireEvent.click(screen.getByRole("button", { name: "Add variant" }));
      type(box("Variant 2 SKU"), "tshirt-basic-l");
      type(box("Variant 2 name"), "Polo Shirt L");

      submit();

      const second = within(screen.getByRole("group", { name: "Variant 2" }));
      expect(await second.findByText("Already exists.")).toBeInTheDocument();
      expect(
        within(screen.getByRole("group", { name: "Variant 1" })).queryByText(
          "Already exists.",
        ),
      ).toBeNull();
      expect(box("Variant 2 SKU")).toHaveAttribute("aria-invalid", "true");
      expect(api.called(create)).toHaveLength(1);
    });

    it("clears every message before the next submit", async () => {
      await openCreate(api);
      await fillValid();
      type(box("SKU"), "tshirt-basic");
      submit();
      await screen.findByText("Already exists.");

      // The same values again: the message would match them, so only the
      // clearing before the submit takes it away.
      api.on(create, () => apiError(500, "internal server error"));
      submit();

      expect(
        await screen.findByText("Could not create the product. Try again."),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.queryByText("Already exists.")).toBeNull(),
      );
    });

    it("shows a message for a field that is not on screen in an alert", async () => {
      await openCreate(api);
      await fillValid();
      api.on(create, () =>
        apiError(422, "Validation failed", {
          variants: ["must have at most 50 variants"],
        }),
      );

      submit();

      const alert = await screen.findByText("Could not create the product.");
      expect(alert.closest(".ant-alert")).toHaveTextContent(
        "Must have at most 50 variants.",
      );
      expect(box("Name")).toHaveValue("Polo Shirt");
    });

    it("shows the unreachable text and keeps the input", async () => {
      await openCreate(api);
      await fillValid();
      api.on(create, () => {
        throw new TypeError("Failed to fetch");
      });

      submit();

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
      expect(box("Name")).toHaveValue("Polo Shirt");
      expect(location()).toBe("/b/BKK/products/new");
    });

    it("shows the API's message for a 403", async () => {
      await openCreate(api);
      await fillValid();
      api.on(create, () => apiError(403, "forbidden"));

      submit();

      expect(
        await screen.findByText("You do not have permission to do this."),
      ).toBeInTheDocument();
    });

    it("ends at the login page when the save answers 401", async () => {
      await openCreate(api);
      await fillValid();
      api.on(create, () => apiError(401, "authentication required"));
      // A "no" to a prompt would drop the navigation to the login page.
      vi.mocked(window.confirm).mockReturnValue(false);

      submit();

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.confirm).not.toHaveBeenCalled();
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fproducts%2Fnew/,
      );
    });
  });

  describe("leaving", () => {
    it("asks before leaving a form with changes, and stays on a no", async () => {
      await openCreate(api);
      type(box("Name"), "Half done");
      vi.mocked(window.confirm).mockReturnValue(false);

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      expect(window.confirm).toHaveBeenCalledTimes(1);
      expect(location()).toBe("/b/BKK/products/new");
      expect(box("Name")).toHaveValue("Half done");
    });

    it("goes to the list on a yes", async () => {
      await openCreate(api);
      type(box("Name"), "Half done");

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      await screen.findByRole("heading", { name: "Products" });
      expect(window.confirm).toHaveBeenCalledTimes(1);
      expect(location()).toMatch(/^\/b\/BKK\/products(\?|$)/);
    });

    it("does not ask when nothing was typed", async () => {
      await openCreate(api);

      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      await screen.findByRole("heading", { name: "Products" });
      expect(window.confirm).not.toHaveBeenCalled();
    });

    it("asks the browser before the page is closed or reloaded", async () => {
      await openCreate(api);
      type(box("Name"), "Half done");

      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);

      expect(event.defaultPrevented).toBe(true);
    });

    it("does not ask the browser when the form is clean", async () => {
      await openCreate(api);

      const event = new Event("beforeunload", { cancelable: true });
      window.dispatchEvent(event);

      expect(event.defaultPrevented).toBe(false);
    });
  });
});
