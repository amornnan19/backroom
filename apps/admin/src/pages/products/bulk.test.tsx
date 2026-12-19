import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearCsrfToken, setCsrfToken } from "../../api/http";
import { createDataProvider } from "../../providers/data-provider";
import { resetSession } from "../../providers/auth-provider";
import {
  apiError,
  cat,
  csrf,
  installFakeApi,
  prod,
  seedProducts,
} from "../../test/fake-api";
import { advance, renderAt, type, type Api } from "./test-utils";

const bulkPatch = "PATCH /api/v1/products/bulk";
const bulkDelete = "DELETE /api/v1/products/bulk";

async function openList(path = "/products") {
  renderAt(path);
  await screen.findByRole("heading", { name: "Products" });
  await screen.findByText("Basic T-Shirt");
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

const box = (name: string) =>
  screen.getByRole("checkbox", { name: `Select ${name}` });

function pick(...names: string[]) {
  names.forEach((name) => fireEvent.click(box(name)));
}

const bar = () => screen.getByRole("region", { name: "Bulk actions" });
// The bar when it has something to say about a selection. At 576 px and wider
// the box is always there; with nothing selected it holds one muted line.
const idleLine =
  "Select products to change their price, archive or delete them.";
const noBar = () => {
  const region = screen.queryByRole("region", { name: "Bulk actions" });
  return region && within(region).queryByText(idleLine) ? null : region;
};

// A button of the bar; its name may carry the reason it is disabled.
const action = (name: string) =>
  within(bar()).getByRole("button", { name: new RegExp(`^${name}`) });

// Three drafts that have no history, so a bulk delete goes through.
function makeDrafts(api: Api) {
  for (const row of api.state.products) {
    if ([prod.oxford, prod.jeans, prod.tote].includes(row.id)) {
      row.status = "draft";
    }
  }
  const used = api.state.variantsInUse;
  api.state.products
    .filter((row) => [prod.oxford, prod.jeans, prod.tote].includes(row.id))
    .forEach((row) => row.variants.forEach((v) => used.delete(v.id)));
}

// jsdom never finishes a CSS animation, and Ant Design waits for the end of one
// before it says a dialog has opened or hides one that closed. This ends every
// one that is running.
function endMotion() {
  for (const el of document.querySelectorAll(
    '[class*="-leave-active"], [class*="-enter-active"], [class*="-appear-active"]',
  )) {
    fireEvent.animationEnd(el);
    fireEvent.transitionEnd(el);
  }
}

// `waitFor`, with the animations ended each time it looks.
function until(check: () => void) {
  return waitFor(() => {
    endMotion();
    check();
  });
}

// The open dialog, once it has opened.
async function openDialog() {
  return within(
    await waitFor(() => {
      endMotion();
      const found = screen.queryAllByRole("dialog");
      expect(found).toHaveLength(1);
      return found[0]!;
    }),
  );
}

const noDialog = () =>
  until(() => expect(screen.queryByRole("dialog")).toBeNull());

const bodyOf = (api: Api, key: string, n = 0) =>
  api.called(key)[n]?.body as Record<string, unknown>;

describe("products bulk actions", () => {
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

  describe("selection", () => {
    it("shows the bar with the count, 1 selected in the singular", async () => {
      await openList();
      expect(noBar()).toBeNull();
      // The box is there before anything is selected, with one muted line.
      expect(within(bar()).getByText(idleLine)).toBeVisible();
      expect(within(bar()).queryByRole("button")).toBeNull();

      pick("Basic T-Shirt");
      expect(bar()).toBeVisible();
      expect(within(bar()).getByText("1 selected")).toHaveAttribute(
        "aria-live",
        "polite",
      );

      pick("Dad Cap");
      expect(within(bar()).getByText("2 selected")).toBeVisible();
      for (const name of [
        "Change price",
        "Archive",
        "Delete",
        "Clear selection",
      ]) {
        expect(action(name)).toBeVisible();
      }

      fireEvent.click(action("Clear selection"));
      expect(noBar()).toBeNull();
      expect(box("Basic T-Shirt")).not.toBeChecked();
    });

    it("keeps the selection across pages and sorts, and the header selects the page", async () => {
      await openList("/products?currentPage=1&pageSize=2");
      expect(order()).toEqual(["Basic T-Shirt", "Canvas Tote"]);

      pick("Basic T-Shirt");
      fireEvent.click(screen.getByTitle("2"));
      await screen.findByText("Dad Cap");
      expect(order()).toEqual(["Dad Cap", "Leather Belt"]);
      expect(within(bar()).getByText("1 selected")).toBeVisible();

      // The header checkbox selects this page only.
      fireEvent.click(
        within(screen.getAllByRole("row")[0]!).getByRole("checkbox"),
      );
      expect(within(bar()).getByText("3 selected")).toBeVisible();
      expect(box("Dad Cap")).toBeChecked();
      expect(box("Leather Belt")).toBeChecked();

      fireEvent.click(screen.getByTitle("1"));
      await screen.findByText("Basic T-Shirt");
      expect(box("Basic T-Shirt")).toBeChecked();
      expect(box("Canvas Tote")).not.toBeChecked();

      // A sort keeps it too.
      fireEvent.click(screen.getByRole("columnheader", { name: "Price" }));
      await waitFor(() => expect(order()[0]).toBe("Dad Cap"));
      expect(within(bar()).getByText("3 selected")).toBeVisible();
    });

    it("is cleared when the search changes", async () => {
      await openList();
      pick("Basic T-Shirt");
      expect(bar()).toBeVisible();

      type(screen.getByPlaceholderText("Search by name or SKU"), "shirt");

      await waitFor(() => expect(noBar()).toBeNull());
      await waitFor(() =>
        expect(order()).toEqual(["Basic T-Shirt", "Oxford Shirt"]),
      );
      expect(box("Basic T-Shirt")).not.toBeChecked();
    });

    it("is cleared when a filter changes", async () => {
      await openList();
      pick("Basic T-Shirt");

      fireEvent.click(screen.getByRole("button", { name: /^Filters/ }));
      const apply = await screen.findByRole("button", { name: "Apply" });
      const form = within(apply.closest("form") as HTMLElement);
      fireEvent.change(form.getByLabelText(/Price from/i), {
        target: { value: "300" },
      });
      fireEvent.click(apply);

      await waitFor(() => expect(noBar()).toBeNull());
    });
  });

  describe("change price", () => {
    async function openModal(...names: string[]) {
      await openList();
      pick(...names);
      fireEvent.click(action("Change price"));
      return openDialog();
    }

    it("sets one price for every selected product", async () => {
      const dialog = await openModal("Basic T-Shirt", "Dad Cap");
      expect(
        screen.getByRole("dialog", { name: "Change price of 2 products" }),
      ).toBeInTheDocument();

      type(dialog.getByRole("textbox", { name: "Price" }), "123.45");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      expect(
        await screen.findByText("Changed the price of 2 products."),
      ).toBeInTheDocument();
      expect(bodyOf(api, bulkPatch)).toEqual({
        ids: [prod.tshirt, prod.cap],
        variables: { price: 12345 },
      });
      await waitFor(() => expect(noBar()).toBeNull());
      await waitFor(() =>
        expect(within(rowOf("Dad Cap")).getByText("฿123.45")).toBeVisible(),
      );
      expect(within(rowOf("Basic T-Shirt")).getByText("฿123.45")).toBeVisible();
      await noDialog();
    });

    it("names one product in the singular", async () => {
      await openModal("Dad Cap");
      expect(
        screen.getByRole("dialog", { name: "Change price of 1 product" }),
      ).toBeInTheDocument();
    });

    it("changes by a percentage", async () => {
      const dialog = await openModal("Basic T-Shirt", "Oxford Shirt");
      fireEvent.click(
        dialog.getByRole("radio", { name: "Change by percentage" }),
      );
      expect(
        dialog.getByText("Use a negative number to lower prices."),
      ).toBeInTheDocument();
      type(dialog.getByRole("textbox", { name: "Percentage" }), "-10");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      await screen.findByText("Changed the price of 2 products.");
      expect(bodyOf(api, bulkPatch)).toEqual({
        ids: [prod.tshirt, prod.oxford],
        variables: { price_percent: -10 },
      });
      await waitFor(() =>
        expect(
          within(rowOf("Basic T-Shirt")).getByText("฿261.00"),
        ).toBeVisible(),
      );
    });

    it("sends a percentage with decimals as a number", async () => {
      const dialog = await openModal("Basic T-Shirt");
      fireEvent.click(
        dialog.getByRole("radio", { name: "Change by percentage" }),
      );
      type(dialog.getByRole("textbox", { name: "Percentage" }), "12.5");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      await screen.findByText("Changed the price of 1 product.");
      expect(bodyOf(api, bulkPatch)).toEqual({
        ids: [prod.tshirt],
        variables: { price_percent: 12.5 },
      });
    });

    it("refuses what is not an amount or a percentage before any request", async () => {
      const dialog = await openModal("Basic T-Shirt");
      const submit = () =>
        fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      submit();
      expect(
        await dialog.findByText("Enter an amount like 1290.00."),
      ).toBeInTheDocument();
      type(dialog.getByRole("textbox", { name: "Price" }), "1.234");
      submit();
      expect(
        await dialog.findByText("Enter an amount like 1290.00."),
      ).toBeInTheDocument();

      fireEvent.click(
        dialog.getByRole("radio", { name: "Change by percentage" }),
      );
      const percent = dialog.getByRole("textbox", { name: "Percentage" });
      for (const [text, message] of [
        ["", "Enter a percentage like -10 or 12.5."],
        ["abc", "Enter a percentage like -10 or 12.5."],
        ["12.345", "Enter a percentage like -10 or 12.5."],
        ["1e1", "Enter a percentage like -10 or 12.5."],
        ["1000.01", "Percentage must be between -99 and 1000."],
        ["-99.01", "Percentage must be between -99 and 1000."],
      ] as const) {
        type(percent, text);
        submit();
        expect(await dialog.findByText(message)).toBeInTheDocument();
      }
      expect(api.called(bulkPatch)).toHaveLength(0);
    });

    it("keeps the dialog open and lists each refused product", async () => {
      // Oxford's variant sells 500 baht under the product price.
      const oxford = api.state.products.find((row) => row.id === prod.oxford)!;
      oxford.variants[0]!.price_delta = -50000;
      const dialog = await openModal("Oxford Shirt", "Canvas Tote", "Dad Cap");
      // Someone deleted the tote since the list was read.
      api.state.products = api.state.products.filter(
        (row) => row.id !== prod.tote,
      );

      type(dialog.getByRole("textbox", { name: "Price" }), "100");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      expect(
        await dialog.findByText("Nothing was changed."),
      ).toBeInTheDocument();
      expect(
        dialog.getByText(
          "“Oxford Shirt”: the new price would make a variant price negative",
        ),
      ).toBeInTheDocument();
      expect(
        dialog.getByText("“Canvas Tote”: no longer exists"),
      ).toBeInTheDocument();
      expect(dialog.queryByText(/Dad Cap/)).toBeNull();
      expect(screen.getByRole("dialog")).toBeInTheDocument();
      expect(dialog.getByRole("textbox", { name: "Price" })).toBeEnabled();
      // The selection is kept, and nothing changed.
      expect(within(bar()).getByText("3 selected")).toBeVisible();
      expect(api.state.products.find((row) => row.id === prod.cap)!.price).toBe(
        25000,
      );
    });

    it("words a failure that is not a refusal", async () => {
      const dialog = await openModal("Basic T-Shirt");
      api.on(bulkPatch, () => apiError(503, "server busy"));
      type(dialog.getByRole("textbox", { name: "Price" }), "10");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      expect(
        await dialog.findByText("Nothing was changed."),
      ).toBeInTheDocument();
      expect(
        dialog.getByText("The server is busy. Try again in a moment."),
      ).toBeInTheDocument();
    });

    it("disables the dialog while the request is on its way", async () => {
      const dialog = await openModal("Basic T-Shirt");
      const release = api.hold(bulkPatch);
      type(dialog.getByRole("textbox", { name: "Price" }), "10");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      await waitFor(() => expect(api.called(bulkPatch)).toHaveLength(1));
      expect(dialog.getByRole("textbox", { name: "Price" })).toBeDisabled();
      expect(dialog.getByRole("button", { name: "Cancel" })).toBeDisabled();
      expect(dialog.getByRole("button", { name: /Change price/ })).toHaveClass(
        "ant-btn-loading",
      );
      // The bar's three buttons are disabled too.
      expect(box("Basic T-Shirt")).toBeDisabled();

      release();
      await screen.findByText("Changed the price of 1 product.");
    });

    it("cancels without a request", async () => {
      const dialog = await openModal("Basic T-Shirt");
      fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));

      await noDialog();
      expect(api.called(bulkPatch)).toHaveLength(0);
      expect(within(bar()).getByText("1 selected")).toBeVisible();
    });

    it("ends the session when the request answers 401", async () => {
      const dialog = await openModal("Basic T-Shirt");
      api.on(bulkPatch, () => apiError(401, "authentication required"));
      type(dialog.getByRole("textbox", { name: "Price" }), "10");
      fireEvent.click(dialog.getByRole("button", { name: "Change price" }));

      await screen.findByRole("button", { name: "Sign in" });
    });
  });

  describe("archive", () => {
    async function ask(...names: string[]) {
      await openList();
      pick(...names);
      fireEvent.click(action("Archive"));
      return openDialog();
    }

    it("asks first, with Cancel focused, and sends nothing on Cancel", async () => {
      const dialog = await ask("Basic T-Shirt", "Oxford Shirt");
      expect(
        screen.getByRole("dialog", { name: "Archive 2 products?" }),
      ).toBeInTheDocument();
      expect(
        dialog.getByText("They stay in the list with the status Archived."),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(dialog.getByRole("button", { name: "Cancel" })).toHaveFocus(),
      );

      fireEvent.click(dialog.getByRole("button", { name: "Cancel" }));
      await noDialog();
      expect(api.called(bulkPatch)).toHaveLength(0);
      expect(within(bar()).getByText("2 selected")).toBeVisible();
    });

    it("archives every selected product with one request", async () => {
      const dialog = await ask("Basic T-Shirt", "Oxford Shirt");
      fireEvent.click(dialog.getByRole("button", { name: "Archive" }));

      expect(
        await screen.findByText("Archived 2 products."),
      ).toBeInTheDocument();
      expect(api.called(bulkPatch)).toHaveLength(1);
      expect(bodyOf(api, bulkPatch)).toEqual({
        ids: [prod.tshirt, prod.oxford],
        variables: { status: "archived" },
      });
      await waitFor(() => expect(noBar()).toBeNull());
      await waitFor(() =>
        expect(
          within(rowOf("Oxford Shirt")).getByText("Archived"),
        ).toBeVisible(),
      );
    });

    it("says nothing was archived, with a line for each refused product", async () => {
      const dialog = await ask("Basic T-Shirt", "Oxford Shirt");
      api.state.products = api.state.products.filter(
        (row) => row.id !== prod.oxford,
      );
      fireEvent.click(dialog.getByRole("button", { name: "Archive" }));

      const alert = await screen.findByText("Nothing was archived.");
      expect(alert).toBeVisible();
      expect(
        screen.getByText("“Oxford Shirt”: no longer exists"),
      ).toBeVisible();
      // The alert is above the table, and the selection is kept.
      expect(
        alert.compareDocumentPosition(screen.getByRole("table")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(within(bar()).getByText("2 selected")).toBeVisible();
      expect(
        api.state.products.find((row) => row.id === prod.tshirt)!.status,
      ).toBe("active");
    });

    it("shows the loading state and disables the rest while it runs", async () => {
      const dialog = await ask("Basic T-Shirt");
      const release = api.hold(bulkPatch);
      fireEvent.click(dialog.getByRole("button", { name: "Archive" }));
      await noDialog();

      // A loading button's name starts with its spinner's.
      const archive = () =>
        within(bar()).getByRole("button", { name: /Archive/ });
      await waitFor(() => expect(archive()).toHaveClass("ant-btn-loading"));
      expect(action("Change price")).toBeDisabled();
      expect(action("Delete")).toBeDisabled();
      expect(archive()).toBeDisabled();
      expect(box("Basic T-Shirt")).toBeDisabled();
      expect(box("Dad Cap")).toBeDisabled();

      release();
      await screen.findByText("Archived 1 product.");
    });
  });

  describe("delete", () => {
    function useClock() {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    }

    it("is disabled, with the reason inside it, when a product is not a draft", async () => {
      await openList();
      pick("Dad Cap", "Basic T-Shirt");

      const button = action("Delete");
      expect(button).toBeDisabled();
      expect(
        within(button).getByText("Only drafts can be deleted"),
      ).toBeVisible();
      fireEvent.click(button);
      expect(api.called(bulkDelete)).toHaveLength(0);

      // Deselecting the product that is not a draft enables it.
      pick("Basic T-Shirt");
      expect(action("Delete")).toBeEnabled();
    });

    it("keeps the rows dimmed with one Undo, and sends nothing on Undo", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      const before = order();
      pick("Oxford Shirt", "Slim Jeans");

      fireEvent.click(action("Delete"));

      expect(
        await within(bar()).findByText("Deleting 2 products…"),
      ).toBeVisible();
      const undo = within(bar()).getByRole("button", { name: "Undo" });
      expect(undo).toHaveFocus();
      expect(order()).toEqual(before);
      for (const name of ["Oxford Shirt", "Slim Jeans"]) {
        expect(rowOf(name)).toHaveClass("backroom-pending");
        expect(within(rowOf(name)).getByText("Deleting…")).toBeVisible();
      }
      // The other rows are not dimmed.
      expect(rowOf("Basic T-Shirt")).not.toHaveClass("backroom-pending");
      expect(api.called(bulkDelete)).toHaveLength(0);

      fireEvent.click(undo);
      await advance(6000);

      expect(api.called(bulkDelete)).toHaveLength(0);
      await waitFor(() =>
        expect(within(bar()).getByText("2 selected")).toBeVisible(),
      );
      expect(rowOf("Oxford Shirt")).not.toHaveClass("backroom-pending");
      expect(action("Delete")).toBeEnabled();
      expect(order()).toEqual(before);
    });

    it("takes Undo away before the request leaves, then deletes every product", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      pick("Oxford Shirt", "Slim Jeans", "Canvas Tote");
      fireEvent.click(action("Delete"));
      await within(bar()).findByRole("button", { name: "Undo" });

      // Shortly before the window ends Undo is gone, and nothing was sent.
      await advance(4700);
      expect(within(bar()).queryByRole("button", { name: "Undo" })).toBeNull();
      expect(api.called(bulkDelete)).toHaveLength(0);
      expect(within(bar()).getByText("Deleting 3 products…")).toBeVisible();

      await advance(1000);
      await waitFor(() => expect(api.called(bulkDelete)).toHaveLength(1));
      expect(bodyOf(api, bulkDelete)).toEqual({
        ids: [prod.oxford, prod.jeans, prod.tote],
      });
      expect(
        await screen.findByText("Deleted 3 products."),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.queryByText("Oxford Shirt")).toBeNull(),
      );
      expect(noBar()).toBeNull();
      expect(order()).toEqual(["Basic T-Shirt", "Dad Cap", "Leather Belt"]);
    });

    it("brings the rows back and lists each refusal on a 422, keeping the selection", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      // The cap is a draft with stock or order history.
      pick("Oxford Shirt", "Dad Cap");
      // Someone activated the oxford since the list was read.
      api.state.products.find((row) => row.id === prod.oxford)!.status =
        "active";
      fireEvent.click(action("Delete"));
      await advance(5600);

      const alert = await screen.findByText("Nothing was deleted.");
      expect(alert).toBeVisible();
      expect(screen.getByText("“Oxford Shirt”: is not a draft")).toBeVisible();
      expect(
        screen.getByText("“Dad Cap”: has stock or order history"),
      ).toBeVisible();
      expect(
        alert.compareDocumentPosition(screen.getByRole("table")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      await waitFor(() =>
        expect(rowOf("Oxford Shirt")).not.toHaveClass("backroom-pending"),
      );
      expect(order()).toHaveLength(6);
      expect(within(bar()).getByText("2 selected")).toBeVisible();
      expect(api.state.products).toHaveLength(6);
    });

    it("words a refusal of a product that is gone", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      pick("Oxford Shirt");
      api.state.products = api.state.products.filter(
        (row) => row.id !== prod.oxford,
      );
      fireEvent.click(action("Delete"));
      await advance(5600);

      expect(
        await screen.findByText("“Oxford Shirt”: no longer exists"),
      ).toBeVisible();
    });

    it("disables Change price and Archive, with the reason, for a selected product whose own delete is pending", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      pick("Oxford Shirt", "Slim Jeans");
      fireEvent.click(
        screen.getByRole("button", { name: "Delete Oxford Shirt" }),
      );
      await within(rowOf("Oxford Shirt")).findByText("Deleting…");

      for (const name of ["Change price", "Archive"]) {
        const button = action(name);
        expect(button).toBeDisabled();
        expect(within(button).getByText("A delete is pending")).toBeVisible();
        fireEvent.click(button);
      }
      expect(screen.queryByRole("dialog")).toBeNull();
      // Clearing the selection is still possible.
      expect(action("Clear selection")).toBeEnabled();

      // Undo takes the product back, and the actions come back with it.
      fireEvent.click(
        screen.getByRole("button", { name: "Undo deleting Oxford Shirt" }),
      );
      await waitFor(() => expect(action("Archive")).toBeEnabled());
      expect(action("Change price")).toBeEnabled();
    });

    it("cannot be started while a single delete is pending, nor the other way round", async () => {
      useClock();
      makeDrafts(api);
      await openList();
      pick("Oxford Shirt");
      fireEvent.click(screen.getByRole("button", { name: "Delete Dad Cap" }));
      await within(rowOf("Dad Cap")).findByText("Deleting…");

      const button = action("Delete");
      expect(button).toBeDisabled();
      expect(
        within(button).getByText("Another delete is pending"),
      ).toBeVisible();
      await advance(6000);
      await waitFor(() => expect(action("Delete")).toBeEnabled());

      // And while the bulk delete is pending, a row's own Delete is disabled.
      fireEvent.click(action("Delete"));
      await within(bar()).findByRole("button", { name: "Undo" });
      // The trash button gives way to a line that says so.
      expect(
        screen.queryByRole("button", { name: /^Delete Slim Jeans/ }),
      ).toBeNull();
      expect(
        within(rowOf("Slim Jeans")).getByText("Delete paused"),
      ).toBeVisible();
      expect(
        within(rowOf("Slim Jeans")).getByRole("link", {
          name: "Edit Slim Jeans",
        }),
      ).toBeVisible();
    });
  });

  describe("the table", () => {
    it("has exactly one reachable Select all checkbox", async () => {
      await openList();
      // jsdom loads no CSS, so what hides rc-table's measuring row
      // (`.ant-table-measure-row { visibility: hidden }`) is checked in the
      // browser run. Here: whatever the measuring row holds, one live "Select
      // all" is outside it.
      const reachable = screen
        .getAllByRole("checkbox", { name: "Select all" })
        .filter((el) => el.closest(".ant-table-measure-row") === null);
      expect(reachable).toHaveLength(1);
    });

    it("keeps the pager total while a bulk delete is pending", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      makeDrafts(api);
      await openList();
      expect(screen.getByText("6 products")).toBeVisible();
      pick("Oxford Shirt", "Slim Jeans", "Canvas Tote");

      fireEvent.click(action("Delete"));
      await within(bar()).findByRole("button", { name: "Undo" });
      expect(screen.getByText("6 products")).toBeVisible();
      await advance(3000);
      expect(screen.getByText("6 products")).toBeVisible();

      await advance(3000);
      await screen.findByText("Deleted 3 products.");
      await screen.findByText("3 products");
    });

    it("keeps Clear selection enabled while a request is pending", async () => {
      await openList();
      pick("Basic T-Shirt");
      const release = api.hold(bulkPatch);
      fireEvent.click(action("Archive"));
      fireEvent.click(
        (await openDialog()).getByRole("button", { name: "Archive" }),
      );
      await waitFor(() => expect(api.called(bulkPatch)).toHaveLength(1));

      expect(action("Clear selection")).toBeEnabled();
      // A row's own Delete waits, and says so in words.
      expect(within(rowOf("Dad Cap")).queryByRole("button")).toBeNull();
      expect(within(rowOf("Dad Cap")).getByText("Delete paused")).toBeVisible();
      release();
      await screen.findByText("Archived 1 product.");
    });
  });

  describe("focus", () => {
    const selectAll = () =>
      screen.getByRole("checkbox", { name: "Select all" });

    it("goes to Select all after Clear selection", async () => {
      await openList();
      pick("Basic T-Shirt");
      fireEvent.click(action("Clear selection"));
      await waitFor(() => expect(selectAll()).toHaveFocus());
    });

    it("goes to Select all after a successful archive", async () => {
      await openList();
      pick("Basic T-Shirt");
      fireEvent.click(action("Archive"));
      fireEvent.click(
        (await openDialog()).getByRole("button", { name: "Archive" }),
      );
      await screen.findByText("Archived 1 product.");
      await waitFor(() => expect(selectAll()).toHaveFocus());
    });

    it("keeps focus off the page body when Undo is replaced by the sending state", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      makeDrafts(api);
      await openList();
      pick("Oxford Shirt");
      fireEvent.click(action("Delete"));
      await within(bar()).findByRole("button", { name: "Undo" });

      await advance(4700);
      expect(within(bar()).queryByRole("button", { name: "Undo" })).toBeNull();
      // Every checkbox is disabled while the delete is on its way, so the
      // list takes the focus: not <body>.
      expect(document.activeElement).not.toBe(document.body);
      expect(document.activeElement?.contains(screen.getByRole("table"))).toBe(
        true,
      );
    });
  });

  describe("the limit of 500", () => {
    it("disables the three actions with their reason, and sends nothing", async () => {
      const seed = seedProducts()[0]!;
      for (let i = 0; i < 495; i++) {
        api.state.products.push({
          ...seed,
          id: `0194a8f0-0000-7000-8000-${String(i + 1).padStart(12, "0")}`,
          sku: `EXTRA-${i}`,
          name: `Extra ${i}`,
          status: "draft",
          variants: [],
        });
      }
      await openList("/products?currentPage=1&pageSize=501");
      await screen.findByText("Extra 494");

      fireEvent.click(
        within(screen.getAllByRole("row")[0]!).getByRole("checkbox"),
      );
      expect(
        within(bar()).getByText("501 selected — deselect 1"),
      ).toBeVisible();
      for (const name of ["Change price", "Archive", "Delete"]) {
        const button = action(name);
        expect(button).toBeDisabled();
        expect(
          within(button).getByText("Select at most 500 products"),
        ).toBeVisible();
        fireEvent.click(button);
      }
      expect(api.called(bulkPatch)).toHaveLength(0);
      expect(api.called(bulkDelete)).toHaveLength(0);

      // One fewer is allowed.
      fireEvent.click(box("Extra 494"));
      expect(within(bar()).getByText("500 selected")).toBeVisible();
      expect(action("Change price")).toBeEnabled();
      expect(action("Archive")).toBeEnabled();
    }, 60000);
  });

  describe("on a phone", () => {
    beforeEach(() => {
      window.innerWidth = 390;
    });

    it("selects a card with its checkbox and shows a sticky bar", async () => {
      await openList();
      expect(screen.queryByRole("table")).toBeNull();

      const checkbox = box("Basic T-Shirt");
      // The class is on the Checkbox itself, which is the only label.
      expect(checkbox.closest("label")).toHaveClass("backroom-select");
      expect(
        checkbox.closest("label")!.parentElement!.closest("label"),
      ).toBeNull();
      fireEvent.click(checkbox);

      expect(bar()).toHaveClass("backroom-bulk-bar-phone");
      expect(within(bar()).getByText("1 selected")).toBeVisible();
      pick("Dad Cap");
      expect(within(bar()).getByText("2 selected")).toBeVisible();

      fireEvent.click(action("Clear selection"));
      expect(noBar()).toBeNull();
    });

    it("archives from a card selection and deletes drafts with Undo", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      makeDrafts(api);
      await openList();
      pick("Basic T-Shirt");
      fireEvent.click(action("Archive"));
      const dialog = await openDialog();
      fireEvent.click(dialog.getByRole("button", { name: "Archive" }));
      await screen.findByText("Archived 1 product.");

      pick("Dad Cap");
      expect(action("Delete")).toBeEnabled();
      fireEvent.click(action("Delete"));
      expect(
        await within(bar()).findByText("Deleting 1 product…"),
      ).toBeVisible();
      expect(within(bar()).getByRole("button", { name: "Undo" })).toHaveFocus();
      expect(
        screen.getByRole("button", { name: "Delete Slim Jeans" }),
      ).toBeDisabled();
      fireEvent.click(within(bar()).getByRole("button", { name: "Undo" }));
      await advance(6000);
      expect(api.called(bulkDelete)).toHaveLength(0);
    });
  });
});

describe("createMany against the fake API", () => {
  let api: Api;
  const provider = createDataProvider();
  const item = (sku: string) => ({
    sku,
    name: `Item ${sku}`,
    category_id: cat.tshirts,
    price: 1000,
    variants: [{ sku: `${sku}-A`, name: "A" }],
  });

  beforeEach(() => {
    api = installFakeApi({ signedIn: true });
    setCsrfToken(csrf);
  });

  afterEach(() => {
    clearCsrfToken();
    vi.unstubAllGlobals();
  });

  it("creates every item in one request", async () => {
    const result = await provider.createMany({
      resource: "products",
      variables: [item("CM-1"), item("CM-2")],
    });
    expect(result.data).toHaveLength(2);
    expect(api.called("POST /api/v1/products/bulk")).toHaveLength(1);
    expect(api.state.products).toHaveLength(8);
  });

  it("creates nothing when one item is refused, and keys the error by position", async () => {
    const bad = { ...item("CM-2"), name: "" };
    await expect(
      provider.createMany({
        resource: "products",
        variables: [item("CM-1"), bad],
      }),
    ).rejects.toMatchObject({
      statusCode: 422,
      errors: { "items.1.name": expect.any(Array) },
    });
    expect(api.state.products).toHaveLength(6);
  });
});
