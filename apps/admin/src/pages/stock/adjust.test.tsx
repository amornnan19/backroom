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
import App from "../../App";
import { resetSession } from "../../providers/auth-provider";
import { apiError, installFakeApi } from "../../test/fake-api";

const post = "POST /api/v1/stock-adjustments";
const list = "GET /api/v1/stock-levels";
// What the success notification says for the first row.
const adjustedText = /^Stock adjusted: TS-BASIC-M now has \d+ on hand\.$/;

// The reads of the list so far, whatever their query.
function listCallsOf(api: Api) {
  return api.calls.filter(
    (call) =>
      call.method === "GET" && call.path.startsWith("/api/v1/stock-levels"),
  );
}

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

async function openStock(path = "/b/BKK/stock") {
  renderAt(path);
  await screen.findByText("TS-BASIC-M");
}

const adjustButton = (sku = "TS-BASIC-M") =>
  screen.getByRole("button", { name: `Adjust ${sku}` });
const dialog = () => screen.getByRole("dialog");
const field = (name: string) => within(dialog()).getByRole("textbox", { name });
const submitButton = () =>
  within(dialog()).getByRole("button", { name: /Adjust stock/ });

function type(el: HTMLElement, value: string) {
  fireEvent.change(el, { target: { value } });
}

// The numbers of one row of the table: on hand, reserved, available.
function numbers(sku: string) {
  const cells = within(
    within(screen.getByRole("main"))
      .getByText(sku)
      .closest("tr") as HTMLElement,
  ).getAllByRole("cell");
  return cells.slice(3, 6).map((cell) => cell.textContent);
}

// jsdom never finishes a CSS animation, and Ant Design waits for the end of one
// before it hides a dialog. This ends every one that is running.
// Lets a close that was asked for start its animation, then ends it: a modal
// that was closed is gone after this, one that was not is still there.
async function settle() {
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 50));
  });
  endMotion();
}

function endMotion() {
  for (const el of document.querySelectorAll(
    '[class*="-leave-active"], [class*="-enter-active"], [class*="-appear-active"]',
  )) {
    fireEvent.animationEnd(el);
    fireEvent.transitionEnd(el);
  }
}

async function closed() {
  await waitFor(() => {
    endMotion();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });
}

async function openModal(sku = "TS-BASIC-M") {
  fireEvent.click(adjustButton(sku));
  await screen.findByRole("dialog");
}

async function fill(
  quantity: string,
  note = "Counted the shelf",
  direction: "Add" | "Remove" = "Add",
) {
  if (direction === "Remove") {
    fireEvent.click(within(dialog()).getByText("Remove"));
  }
  type(field("Quantity"), quantity);
  type(field("Reason"), note);
}

async function submit() {
  fireEvent.click(submitButton());
}

describe("adjusting stock", () => {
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

  describe("the modal", () => {
    it("names the level, its numbers and the fields, with Add chosen", async () => {
      await openStock();
      await openModal();

      const modal = within(dialog());
      expect(
        modal.getByText("Adjust stock", { selector: ".ant-modal-title" }),
      ).toBeInTheDocument();
      const sku = modal.getByText("TS-BASIC-M");
      expect(sku.closest("strong")).not.toBeNull();
      expect(sku.closest("div")).toHaveTextContent("TS-BASIC-M · M");
      const onHand = modal.getByText("On hand: 12 · Reserved: 2");
      expect(onHand).not.toHaveClass("ant-typography-secondary");
      expect(modal.getByRole("radio", { name: "Add" })).toBeChecked();
      expect(field("Quantity")).toHaveAttribute("inputmode", "numeric");
      expect(modal.getByText("New on hand: —")).toBeInTheDocument();
      expect(modal.getByText("0 / 500")).toBeInTheDocument();
      expect(modal.getByRole("button", { name: "Cancel" })).toBeEnabled();
    });

    it("puts the focus on Quantity once the modal has opened", async () => {
      await openStock();
      await openModal();

      await waitFor(() => {
        endMotion();
        expect(field("Quantity")).toHaveFocus();
      });
    });

    it("leaves Reserved out when nothing is reserved", async () => {
      await openStock();
      await openModal("TS-BASIC-L");

      expect(within(dialog()).getByText("On hand: 7")).toBeInTheDocument();
    });

    it("says what is wrong with the quantity and the reason, and sends nothing", async () => {
      await openStock();
      await openModal();

      await submit();
      expect(
        await within(dialog()).findByText("Enter a whole number."),
      ).toBeInTheDocument();
      expect(
        await within(dialog()).findByText("Reason is required."),
      ).toBeInTheDocument();

      for (const [value, message] of [
        ["1.5", "Enter a whole number."],
        ["abc", "Enter a whole number."],
        ["0", "Quantity must be at least 1."],
        ["-3", "Quantity must be at least 1."],
        ["1000001", "Quantity is too large."],
      ] as const) {
        type(field("Quantity"), value);
        expect(await within(dialog()).findByText(message)).toBeInTheDocument();
      }
      type(field("Reason"), "x".repeat(501));
      expect(
        await within(dialog()).findByText(
          "Reason must be 500 characters or fewer.",
        ),
      ).toBeInTheDocument();
      expect(within(dialog()).getByText("501 / 500")).toBeInTheDocument();
      expect(api.called(post)).toHaveLength(0);
    });

    it("shows the new on hand as the user types, for Add and for Remove", async () => {
      await openStock();
      await openModal();

      type(field("Quantity"), "5");
      expect(within(dialog()).getByText("New on hand: 17")).toBeInTheDocument();
      fireEvent.click(within(dialog()).getByText("Remove"));
      expect(within(dialog()).getByText("New on hand: 7")).toBeInTheDocument();
      type(field("Quantity"), "12");
      expect(within(dialog()).getByText("New on hand: 0")).toBeInTheDocument();
    });

    it("says it is below zero, disables the button and gives the reason inside it", async () => {
      await openStock();
      await openModal();
      await fill("13", "Lost", "Remove");

      // The result and the sentence are two lines, with the true minus sign.
      expect(within(dialog()).getByText("New on hand: −1")).toBeInTheDocument();
      expect(within(dialog()).getByText("This is below zero.")).not.toBe(
        within(dialog()).getByText("New on hand: −1"),
      );
      expect(submitButton()).toBeDisabled();
      expect(submitButton()).toHaveTextContent("Stock cannot go below zero");
      // The reason is a second line of its own, not beside the label.
      expect(submitButton()).toHaveClass("backroom-two-line");
      fireEvent.click(submitButton());
      expect(api.called(post)).toHaveLength(0);

      type(field("Quantity"), "10");
      expect(submitButton()).toBeEnabled();
      expect(submitButton()).not.toHaveTextContent("below zero");
      expect(submitButton()).not.toHaveClass("backroom-two-line");
    });

    it("says it is under what is reserved, disables the button and gives the reason inside it", async () => {
      await openStock();
      await openModal();
      await fill("11", "Write-off", "Remove");

      expect(within(dialog()).getByText("New on hand: 1")).toBeInTheDocument();
      expect(
        within(dialog()).getByText("1 left; 2 are reserved for orders."),
      ).toBeInTheDocument();
      expect(submitButton()).toBeDisabled();
      expect(submitButton()).toHaveTextContent(
        "Stock cannot go below what is reserved",
      );
      expect(submitButton()).toHaveClass("backroom-two-line");
      fireEvent.click(submitButton());
      expect(api.called(post)).toHaveLength(0);

      type(field("Quantity"), "10");
      expect(submitButton()).toBeEnabled();
      expect(within(dialog()).queryByText(/left;/)).not.toBeInTheDocument();
    });

    it("says it in the singular under the button's line when one is reserved", async () => {
      api.state.stock[0]!.reserved = 1;
      await openStock();
      await openModal();
      await fill("12", "Write-off", "Remove");

      expect(
        within(dialog()).getByText("0 left; 1 is reserved for orders."),
      ).toBeInTheDocument();
    });

    it("opens empty each time", async () => {
      await openStock();
      await openModal();
      await fill("3", "Typed");
      fireEvent.click(within(dialog()).getByRole("button", { name: "Cancel" }));
      await closed();

      await openModal();

      expect(field("Quantity")).toHaveValue("");
      expect(field("Reason")).toHaveValue("");
    });
  });

  describe("saving", () => {
    it("sends the variant, a positive delta for Add and the trimmed reason", async () => {
      await openStock();
      await openModal();
      await fill("5", "  Delivery found  ");
      await submit();

      await waitFor(() => expect(api.called(post)).toHaveLength(1));
      expect(api.called(post)[0]!.body).toEqual({
        variant_id: api.state.stock[0]!.variant.id,
        delta: 5,
        note: "Delivery found",
      });
    });

    it("sends a negative delta for Remove", async () => {
      await openStock();
      await openModal();
      await fill("3", "Damaged", "Remove");
      await submit();

      await waitFor(() => expect(api.called(post)).toHaveLength(1));
      expect(api.called(post)[0]!.body).toMatchObject({ delta: -3 });
    });

    it("keeps the old number until the server answers, then closes and shows the server's number", async () => {
      await openStock();
      await openModal();
      await fill("5");
      const release = api.hold(post);
      await submit();

      await waitFor(() => expect(api.called(post)).toHaveLength(1));
      // Pessimistic: the row, the modal's own line and the list are as they
      // were.
      expect(numbers("TS-BASIC-M")).toEqual(["12", "2", "10"]);
      expect(
        within(dialog()).getByText("On hand: 12 · Reserved: 2"),
      ).toBeInTheDocument();
      expect(screen.queryByText(adjustedText)).not.toBeInTheDocument();
      // Everything in the modal is off, and it cannot be closed.
      expect(field("Quantity")).toBeDisabled();
      expect(field("Reason")).toBeDisabled();
      expect(
        within(dialog()).getByRole("radio", { name: "Remove" }),
      ).toBeDisabled();
      expect(
        within(dialog()).getByRole("button", { name: "Cancel" }),
      ).toBeDisabled();
      expect(submitButton()).toHaveClass("ant-btn-loading");
      expect(
        within(dialog()).queryByRole("button", { name: "Close" }),
      ).not.toBeInTheDocument();
      fireEvent.keyDown(dialog(), { key: "Escape", keyCode: 27 });
      fireEvent.click(document.querySelector(".ant-modal-wrap")!);
      await settle();
      expect(screen.getByRole("dialog")).toBeInTheDocument();

      await act(async () => release());

      expect(
        await screen.findByText(
          "Stock adjusted: TS-BASIC-M now has 17 on hand.",
        ),
      ).toBeInTheDocument();
      await closed();
      expect(numbers("TS-BASIC-M")).toEqual(["17", "2", "15"]);
      await waitFor(() => expect(adjustButton()).toHaveFocus());
    });

    it("sends one request when the second click comes in a later task", async () => {
      await openStock();
      await openModal();
      await fill("5");
      const release = api.hold(post);

      fireEvent.click(submitButton());
      // The form's validation resolves, and the first request starts.
      await act(() => Promise.resolve());
      await new Promise((resolve) => setTimeout(resolve, 0));
      fireEvent.click(submitButton());
      fireEvent.submit(dialog().querySelector("form")!);
      await new Promise((resolve) => setTimeout(resolve, 0));
      await act(async () => release());

      await screen.findByText(adjustedText);
      expect(api.called(post)).toHaveLength(1);
    });

    it("sends one request for a double click", async () => {
      await openStock();
      await openModal();
      await fill("5");
      const release = api.hold(post);

      fireEvent.click(submitButton());
      fireEvent.click(submitButton());
      await act(async () => release());

      await screen.findByText(adjustedText);
      expect(api.called(post)).toHaveLength(1);
    });
  });

  describe("the answer does not wait for the list", () => {
    it("closes on a 201 while the list read never ends, and the row shows the answer", async () => {
      await openStock();
      await openModal();
      await fill("5");
      const releaseList = api.hold(list);
      await submit();

      expect(
        await screen.findByText(
          "Stock adjusted: TS-BASIC-M now has 17 on hand.",
        ),
      ).toBeInTheDocument();
      await closed();
      expect(numbers("TS-BASIC-M")).toEqual(["17", "2", "15"]);
      // The list was asked for again, and is still on its way.
      await waitFor(() => expect(listCallsOf(api).length).toBeGreaterThan(1));
      await act(async () => releaseList());
    });

    it("shows a refusal at once while the list read never ends, and the modal can be cancelled", async () => {
      await openStock();
      await openModal();
      await fill("10", "Write-off", "Remove");
      api.state.stock[0]!.on_hand = 4;
      const releaseList = api.hold(list);
      await submit();

      expect(
        await within(dialog()).findByText(
          "You cannot remove more than is on hand.",
        ),
      ).toBeInTheDocument();
      const cancel = within(dialog()).getByRole("button", { name: "Cancel" });
      expect(cancel).toBeEnabled();
      fireEvent.click(cancel);
      await closed();
      await act(async () => releaseList());
    });

    it("words the refusal again from the list when it arrives", async () => {
      await openStock();
      await openModal();
      await fill("10", "Sold", "Remove");
      api.state.stock[0]!.on_hand = 4;
      const releaseList = api.hold(list);
      await submit();
      await within(dialog()).findByText(
        "You cannot remove more than is on hand.",
      );

      await act(async () => releaseList());

      expect(
        await within(dialog()).findByText(
          "Only 4 on hand now. You cannot remove more than that.",
        ),
      ).toBeInTheDocument();
    });

    it("keeps the wording that needs no number when the list cannot be read", async () => {
      await openStock();
      await openModal();
      await fill("10", "Sold", "Remove");
      api.state.stock[0]!.on_hand = 4;
      api.on(list, () => apiError(503, "unavailable"));
      await submit();

      await within(dialog()).findByText(
        "You cannot remove more than is on hand.",
      );
      await waitFor(() => expect(listCallsOf(api).length).toBeGreaterThan(1));
      await settle();
      expect(
        within(dialog()).getByText("You cannot remove more than is on hand."),
      ).toBeInTheDocument();
    });

    it("shows a refusal that arrives after the page was left, until it is dismissed", async () => {
      await openStock();
      await openModal();
      await fill("10", "Write-off", "Remove");
      api.state.stock[0]!.on_hand = 4;
      window.confirm = vi.fn(() => true);
      const release = api.hold(post);
      await submit();
      await waitFor(() => expect(api.called(post)).toHaveLength(1));

      // The page asks before it is left, and the user leaves anyway.
      fireEvent.click(screen.getByRole("link", { name: "Categories" }));
      expect(window.confirm).toHaveBeenCalledTimes(1);
      await waitFor(() =>
        expect(window.location.pathname).toBe("/b/BKK/categories"),
      );
      await act(async () => release());

      expect(
        await screen.findByText(
          "The stock adjustment for TS-BASIC-M was not saved.",
        ),
      ).toBeInTheDocument();
      expect(
        screen.getByText("You cannot remove more than is on hand."),
      ).toBeInTheDocument();
      // `duration: 0`: it stays.
      await act(async () => {
        await new Promise((resolve) => setTimeout(resolve, 4500));
      });
      expect(
        screen.getByText("The stock adjustment for TS-BASIC-M was not saved."),
      ).toBeInTheDocument();
    }, 15000);

    it("asks before the page is left while the request is on its way, and not after", async () => {
      await openStock();
      await openModal();
      await fill("5");
      window.confirm = vi.fn(() => false);
      const release = api.hold(post);
      await submit();
      await waitFor(() => expect(api.called(post)).toHaveLength(1));

      fireEvent.click(screen.getByRole("link", { name: "Categories" }));
      expect(window.confirm).toHaveBeenCalledTimes(1);
      expect(window.location.pathname).toBe("/b/BKK/stock");

      await act(async () => release());
      await screen.findByText(adjustedText);
      await closed();
      fireEvent.click(screen.getByRole("link", { name: "Categories" }));
      expect(window.confirm).toHaveBeenCalledTimes(1);
    });
  });

  describe("refusals stay in the modal with the input kept", () => {
    const kept = async (quantity: string, note: string, enabled = true) => {
      // A modal that was closed would only be hidden once its animation ends.
      await settle();
      expect(screen.getByRole("dialog")).toBeInTheDocument();
      expect(field("Quantity")).toHaveValue(quantity);
      expect(field("Reason")).toHaveValue(note);
      if (enabled) {
        expect(submitButton()).toBeEnabled();
      }
    };

    it("says the server's number when the page was stale and the browser's own check passed", async () => {
      await openStock();
      await openModal();
      // Someone else took stock out: the server has 4, the page says 12.
      api.state.stock[0]!.on_hand = 4;
      api.state.stock[0]!.available = 2;
      await fill("10", "Sold at the market", "Remove");
      expect(within(dialog()).getByText("New on hand: 2")).toBeInTheDocument();
      await submit();

      expect(
        await within(dialog()).findByText(
          "Only 4 on hand now. You cannot remove more than that.",
        ),
      ).toBeInTheDocument();
      // The list was read again, and the modal's own line follows it.
      expect(
        within(dialog()).getByText("On hand: 4 · Reserved: 2"),
      ).toBeInTheDocument();
      expect(numbers("TS-BASIC-M")).toEqual(["4", "2", "2"]);
      // 4 on hand, so the browser's own check now refuses 10 too.
      await kept("10", "Sold at the market", false);
      expect(submitButton()).toBeDisabled();
      expect(submitButton()).toHaveTextContent("Stock cannot go below zero");
      expect(
        within(dialog()).getByRole("radio", { name: "Remove" }),
      ).toBeChecked();
    });

    it("says how much is reserved", async () => {
      await openStock();
      await openModal("TS-BASIC-L");
      // Orders took stock while the page was open: the page says none.
      api.state.stock.find((r) => r.variant.sku === "TS-BASIC-L")!.reserved = 5;
      await fill("5", "Write-off", "Remove");
      await submit();

      expect(
        await within(dialog()).findByText(
          "5 are reserved for orders. You cannot go below that.",
        ),
      ).toBeInTheDocument();
      // The page now knows 5 are reserved, so the button is off.
      await kept("5", "Write-off", false);
      expect(submitButton()).toBeDisabled();
    });

    it("says it in the singular when one is reserved", async () => {
      await openStock();
      await openModal("TS-BASIC-L");
      api.state.stock.find((r) => r.variant.sku === "TS-BASIC-L")!.reserved = 1;
      await fill("7", "Write-off", "Remove");
      await submit();

      expect(
        await within(dialog()).findByText(
          "1 is reserved for orders. You cannot go below that.",
        ),
      ).toBeInTheDocument();
    });

    it("says when the result is more than can be recorded", async () => {
      await openStock();
      await openModal();
      api.state.stock[0]!.on_hand = 2_147_483_000;
      await fill("1000000", "Big delivery");
      await submit();

      expect(
        await within(dialog()).findByText(
          "That is more stock than can be recorded.",
        ),
      ).toBeInTheDocument();
      await kept("1000000", "Big delivery");
    });

    it("says in an alert when the variant is gone", async () => {
      await openStock();
      await openModal();
      api.on(post, () =>
        apiError(422, "Validation failed", { variant_id: ["does not exist"] }),
      );
      await fill("5");
      await submit();

      expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
        "This product variant no longer exists.",
      );
      await kept("5", "Counted the shelf");
    });

    it("puts a problem with the reason under Reason", async () => {
      await openStock();
      await openModal();
      api.on(post, () =>
        apiError(422, "Validation failed", {
          note: ["contains an invalid character"],
        }),
      );
      await fill("5");
      await submit();

      expect(
        await within(dialog()).findByText(
          "Reason contains an invalid character.",
        ),
      ).toBeInTheDocument();
      await kept("5", "Counted the shelf");
    });

    it("says in an alert when the user may not adjust stock, and the row action goes", async () => {
      await openStock();
      await openModal();
      api.state.held = api.state.held.filter((p) => p !== "stock:adjust");
      await fill("5");
      await submit();

      expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
        "You do not have permission to adjust stock.",
      );
      await kept("5", "Counted the shelf");
      // The permissions are read again: the modal stays, the action is gone.
      await waitFor(() =>
        expect(
          screen.queryByRole("button", { name: "Adjust TS-BASIC-M" }),
        ).not.toBeInTheDocument(),
      );
      expect(screen.getByRole("dialog")).toBeInTheDocument();
      expect(api.called(post)).toHaveLength(1);
    });

    it.each([
      [
        "a branch the user lost",
        () => apiError(403, "no access to this branch"),
        "No access to this branch.",
      ],
      [
        "a conflict",
        () => apiError(409, "conflict"),
        "Could not adjust stock. Try again.",
      ],
      [
        "too many requests",
        () =>
          apiError(429, "rate limited", undefined, { "Retry-After": "120" }),
        "Too many requests. Try again in 2 minutes.",
      ],
      [
        "a busy server",
        () => apiError(503, "unavailable"),
        "The server is busy. Try again in a moment.",
      ],
      [
        "no answer",
        () => {
          throw new TypeError("Failed to fetch");
        },
        "Cannot reach the server. Check your connection.",
      ],
    ])(
      "shows %s in an alert and lets the user try again",
      async (_, answer, text) => {
        await openStock();
        await openModal();
        api.on(post, answer);
        await fill("5");
        await submit();

        expect(await within(dialog()).findByRole("alert")).toHaveTextContent(
          text,
        );
        await kept("5", "Counted the shelf");

        api.off(post);
        await submit();
        expect(await screen.findByText(adjustedText)).toBeInTheDocument();
        expect(
          within(screen.getByRole("main")).queryByRole("alert"),
        ).not.toBeInTheDocument();
      },
    );

    it("clears the earlier refusal when the next answer is a success", async () => {
      await openStock();
      await openModal("TS-BASIC-L");
      api.state.stock.find((r) => r.variant.sku === "TS-BASIC-L")!.reserved = 5;
      await fill("5", "Write-off", "Remove");
      await submit();
      await within(dialog()).findByText(
        "5 are reserved for orders. You cannot go below that.",
      );

      type(field("Quantity"), "1");
      await submit();

      await screen.findByText("Stock adjusted: TS-BASIC-L now has 6 on hand.");
      expect(numbers("TS-BASIC-L")).toEqual(["6", "5", "1"]);
    });
  });

  describe("permissions", () => {
    it("has no Adjust action without stock:adjust, but still History", async () => {
      api.state.held = api.state.held.filter((p) => p !== "stock:adjust");
      await openStock();

      expect(
        screen.queryByRole("button", { name: /^Adjust / }),
      ).not.toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "History of TS-BASIC-M" }),
      ).toBeInTheDocument();
    });

    it("keeps the page and the open modal when the permissions are read again and are gone", async () => {
      await openStock();
      await openModal();
      await fill("5");
      api.state.held = api.state.held.filter(
        (p) => p !== "stock:adjust" && p !== "stock:list",
      );
      await submit();

      expect(
        await screen.findByText("Your permissions changed."),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          "You can no longer adjust stock in this branch. What you entered is kept until you leave this page.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole("dialog")).toBeInTheDocument();
      expect(field("Quantity")).toHaveValue("5");
      expect(field("Reason")).toHaveValue("Counted the shelf");
      expect(
        screen.queryByText("You do not have permission to see this page."),
      ).not.toBeInTheDocument();
    });
  });

  describe("links and phone width", () => {
    it("links each row to its movements", async () => {
      await openStock();

      const link = screen.getByRole("link", {
        name: "History of TS-BASIC-M",
      });
      expect(link).toHaveAttribute(
        "href",
        `/b/BKK/stock/movements?variant=${api.state.stock[0]!.variant.id}`,
      );
      fireEvent.click(link);
      await waitFor(() =>
        expect(window.location.pathname).toBe("/b/BKK/stock/movements"),
      );
      expect(window.location.search).toBe(
        `?variant=${api.state.stock[0]!.variant.id}`,
      );
    });

    it("has Adjust and History as touch buttons on each card", async () => {
      window.innerWidth = 390;
      await openStock();

      const card = within(screen.getByRole("main"))
        .getByText("TS-BASIC-M")
        .closest("li")!;
      expect(
        within(card).getByRole("button", { name: "Adjust TS-BASIC-M" }),
      ).toHaveClass("backroom-touch");
      expect(
        within(card).getByRole("link", { name: "History of TS-BASIC-M" }),
      ).toHaveClass("backroom-touch");
      await openModal();
      // The control that picks Add or Remove is a touch target too.
      expect(within(dialog()).getByRole("radiogroup")).toHaveClass(
        "ant-segmented-lg",
      );
      await fill("2");
      await submit();
      await screen.findByText(adjustedText);
      expect(
        within(
          within(screen.getByRole("main"))
            .getByText("TS-BASIC-M")
            .closest("li")!,
        ).getByText(/On hand 14/),
      ).toBeInTheDocument();
    });
  });

  it("shows an adjustment first in the movements afterwards", async () => {
    await openStock();
    await openModal();
    await fill("5", "Found a box");
    await submit();
    await screen.findByText(adjustedText);

    fireEvent.click(screen.getByText("Movements"));

    await screen.findByText("+5 added");
    const first = screen.getAllByRole("row")[1]!;
    expect(first).toHaveTextContent("TS-BASIC-M");
    expect(first).toHaveTextContent("Adjustment");
    expect(first).toHaveTextContent("Found a box");
  });
});
