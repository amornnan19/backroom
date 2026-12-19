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

const list = "GET /api/v1/stock-movements";

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

// The list requests the page has sent, as their query parameters.
function listCalls(api: Api) {
  return api.calls
    .filter((call) => call.method === "GET")
    .filter((call) => /^\/api\/v1\/stock-movements(\?|$)/.test(call.path))
    .map((call) => new URL(call.path, "http://fake.test").searchParams);
}

const cursors = (api: Api) => listCalls(api).map((p) => p.get("cursor"));

async function openMovements(path = "/b/BKK/stock/movements") {
  renderAt(path);
  await screen.findByRole("heading", { name: "Stock" });
  await screen.findByText("+45 added");
}

// The rows of the table, header left out.
const rows = () => screen.getAllByRole("row").slice(1);

// A stand-in for the browser's IntersectionObserver, with the shape the DOM
// specification gives it (https://w3c.github.io/IntersectionObserver/):
// `new IntersectionObserver(callback, options)`, `observe(target)`,
// `disconnect()`; the callback gets a list of IntersectionObserverEntry
// (`isIntersecting`, `target`, `intersectionRatio`, ...) and the observer
// itself, and runs when a target's intersection changes. A real observer also
// reports once when it starts observing; `reportOnObserve` says what that
// first report is, so a test can have the end of the list in view or not.
type Entry = Pick<
  IntersectionObserverEntry,
  "isIntersecting" | "target" | "intersectionRatio"
>;
class FakeObserver {
  static all: FakeObserver[] = [];
  static reportOnObserve = false;
  targets: Element[] = [];
  disconnected = false;
  constructor(
    private callback: (entries: Entry[], observer: FakeObserver) => void,
    readonly options?: IntersectionObserverInit,
  ) {
    FakeObserver.all.push(this);
  }
  observe(target: Element) {
    this.targets.push(target);
    if (FakeObserver.reportOnObserve) {
      queueMicrotask(() => this.report(true));
    }
  }
  unobserve() {}
  disconnect() {
    this.disconnected = true;
  }
  takeRecords() {
    return [];
  }
  report(isIntersecting: boolean) {
    if (this.disconnected) {
      return;
    }
    this.callback(
      this.targets.map((target) => ({
        isIntersecting,
        target,
        intersectionRatio: isIntersecting ? 1 : 0,
      })),
      this,
    );
  }
  static live() {
    return FakeObserver.all.filter((o) => !o.disconnected);
  }
}

// The end of the list comes into view.
async function scrollToEnd() {
  await act(async () => {
    FakeObserver.live().at(-1)!.report(true);
  });
}

describe("stock movements", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    FakeObserver.all = [];
    FakeObserver.reportOnObserve = false;
    vi.stubGlobal("IntersectionObserver", FakeObserver);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("the first page", () => {
    it("shows the branch, the switch and the columns, newest first", async () => {
      await openMovements();

      expect(screen.getByText("Branch: BKK — Bangkok")).toBeInTheDocument();
      expect(screen.getByRole("radio", { name: "Movements" })).toBeChecked();
      expect(
        screen.getAllByRole("columnheader").map((cell) => cell.textContent),
      ).toEqual(["Date", "SKU", "Product", "Change", "Reason", "By", "Note"]);
      expect(rows()).toHaveLength(20);
      const cells = (row: HTMLElement) =>
        within(row)
          .getAllByRole("cell")
          .map((cell) => cell.textContent);
      // Movement 45: a purchase by a person, with no note.
      expect(cells(rows()[0]!).slice(1)).toEqual([
        "TS-BASIC-M",
        "Basic T-Shirt",
        "+45 added",
        "Purchase",
        "Owner Example",
        "—",
      ]);
      // Movement 44: a transfer with no staff member.
      expect(cells(rows()[1]!).slice(1)).toEqual([
        "JE-SLIM-32",
        "Slim Jeans",
        "+44 added",
        "Transfer",
        "—",
        "Movement number 44",
      ]);
      expect(cursors(api)).toEqual([""]);
      expect(listCalls(api)[0]!.get("per_page")).toBe("20");
      expect(listCalls(api)[0]!.has("sort")).toBe(false);
    });

    it("writes a removal with a true minus sign and a word, not only a colour", async () => {
      await openMovements();

      // Movement 41 is a sale.
      expect(screen.getByText("−41 removed")).toBeInTheDocument();
    });

    it("keeps its shape: fixed layout and widths, Product and By on one line with the full text in the title", async () => {
      await openMovements();

      const table = screen.getByRole("table");
      expect(table).toHaveStyle({ tableLayout: "fixed" });
      const widths = [...table.querySelectorAll("colgroup col")].map(
        (col) => (col as HTMLElement).style.width,
      );
      expect(widths).toEqual([
        "170px",
        "180px",
        "18%",
        "130px",
        "120px",
        "160px",
      ]); // Note takes what is left: rc-table writes no `col` for it
      const row = rows()[0]!;
      expect(within(row).getByText("Basic T-Shirt")).toHaveAttribute(
        "title",
        "Basic T-Shirt",
      );
      expect(within(row).getByText("Owner Example")).toHaveAttribute(
        "title",
        "Owner Example",
      );
      expect(within(row).getByText("Basic T-Shirt").closest("td")).toHaveClass(
        "ant-table-cell-ellipsis",
      );
    });

    it("clips a note to two lines and keeps all of it in the title", async () => {
      await openMovements();

      const note = screen.getByText("Movement number 44");
      expect(note).toHaveAttribute("title", "Movement number 44");
      expect(note).toHaveStyle({ overflow: "hidden" });
    });

    it("shows only the branch's own movements", async () => {
      renderAt("/b/CNX/stock/movements");

      await screen.findByText("+46 added");
      expect(rows()).toHaveLength(2);
      expect(screen.getByText("Branch: CNX — Chiang Mai")).toBeInTheDocument();
    });

    it("is reached from the Levels view and goes back to it", async () => {
      renderAt("/b/BKK/stock");
      await screen.findByText("TS-BASIC-M");

      fireEvent.click(screen.getByText("Movements"));
      await screen.findByText("+45 added");
      expect(window.location.pathname).toBe("/b/BKK/stock/movements");

      fireEvent.click(screen.getByText("Levels"));
      await screen.findByText("TS-BASIC-M");
      expect(window.location.pathname).toBe("/b/BKK/stock");
    });

    it("needs stock:list", async () => {
      api.state.held = api.state.held.filter((p) => p !== "stock:list");
      renderAt("/b/BKK/stock/movements");

      expect(
        await screen.findByText("You do not have permission to see this page."),
      ).toBeInTheDocument();
      expect(listCalls(api)).toHaveLength(0);
    });
  });

  describe("loading more", () => {
    it("loads the next page each time the end comes into view, until the end", async () => {
      await openMovements();

      await scrollToEnd();
      await waitFor(() => expect(rows()).toHaveLength(40));
      await scrollToEnd();
      await waitFor(() => expect(rows()).toHaveLength(45));

      expect(screen.getByText("No more movements.")).toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: "Load more" }),
      ).not.toBeInTheDocument();
      // The cursors are the server's: each page asks after the one before.
      const sent = cursors(api);
      expect(sent).toHaveLength(3);
      expect(sent[0]).toBe("");
      expect(new Set(sent).size).toBe(3);
      expect(sent[1]!.startsWith("after:")).toBe(true);
      // No row twice, none missing: 45 distinct movements, newest first.
      const deltas = rows().map(
        (row) => within(row).getAllByRole("cell")[3]!.textContent,
      );
      expect(deltas).toHaveLength(45);
      const numbers = deltas.map((text) =>
        Math.abs(Number(text!.replace(/\D/g, ""))),
      );
      expect(numbers).toEqual(Array.from({ length: 45 }, (_, i) => 45 - i));
    });

    it("watches the end of the list 200 px before it is in view", async () => {
      await openMovements();

      expect(FakeObserver.live().at(-1)!.options?.rootMargin).toBe(
        "0px 0px 200px 0px",
      );
    });

    it("loads the next page when the end is already in view as the list appears", async () => {
      FakeObserver.reportOnObserve = true;
      renderAt("/b/BKK/stock/movements");

      await waitFor(() => expect(rows()).toHaveLength(45));
      expect(screen.getByText("No more movements.")).toBeInTheDocument();
    });

    it("loads with the Load more button too, which reads Loading… and is off meanwhile", async () => {
      await openMovements();
      const release = api.hold(list, (call) => call.path.includes("after"));

      fireEvent.click(screen.getByRole("button", { name: "Load more" }));

      const busy = await screen.findByRole("button", { name: /Loading…/ });
      expect(busy).toHaveAttribute("aria-disabled", "true");
      await act(async () => release());
      await waitFor(() => expect(rows()).toHaveLength(40));
      expect(
        await screen.findByRole("button", { name: "Load more" }),
      ).toHaveAttribute("aria-disabled", "false");
    });

    it("keeps the focus on Load more while a page loads and after it arrives", async () => {
      await openMovements();
      const button = screen.getByRole("button", { name: "Load more" });
      button.focus();
      const release = api.hold(list, (call) => call.path.includes("after"));

      // Enter on a focused button is a click.
      fireEvent.click(button);

      await screen.findByRole("button", { name: /Loading…/ });
      expect(button).toHaveFocus();
      await act(async () => release());
      await waitFor(() => expect(rows()).toHaveLength(40));
      expect(button).toHaveFocus();
    });

    it("asks for one page at a time, however often the end is reported", async () => {
      await openMovements();
      const release = api.hold(list, (call) => call.path.includes("after"));

      await scrollToEnd();
      await waitFor(() => expect(cursors(api)).toHaveLength(2));
      await scrollToEnd();
      await scrollToEnd();
      fireEvent.click(screen.getByRole("button", { name: /Loading…/ }));
      await act(async () => release());

      await waitFor(() => expect(rows()).toHaveLength(40));
      expect(cursors(api)).toHaveLength(2);
    });

    it("keeps the rows and shows the error with Retry under them when a page fails, and does not retry by itself", async () => {
      await openMovements();
      api.on(list, () => apiError(500, "internal server error"));

      await scrollToEnd();

      const alert = await screen.findByText("Could not load stock movements.");
      expect(rows()).toHaveLength(20);
      // Under the rows, not above them.
      expect(
        screen.getByRole("table").compareDocumentPosition(alert) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(
        screen.queryByRole("button", { name: "Load more" }),
      ).not.toBeInTheDocument();
      // The observer is gone: nothing asks again.
      const before = cursors(api).length;
      expect(FakeObserver.live()).toHaveLength(0);
      await act(async () => {
        await new Promise((r) => setTimeout(r, 50));
      });
      expect(cursors(api)).toHaveLength(before);

      api.off(list);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() => expect(rows()).toHaveLength(40));
      expect(
        screen.queryByText("Could not load stock movements."),
      ).not.toBeInTheDocument();
    });

    it("does not reshuffle the rows or repeat one when a movement is written meanwhile", async () => {
      await openMovements();
      // Another tab adjusts stock.
      const first = api.state.movements.find(
        (m) => m.note === "Movement number 44",
      )!;
      api.state.movementSeq += 1;
      api.state.movements.push({
        ...first,
        id: `0194a8f0-0000-7000-8000-${(0x700000 + api.state.movementSeq).toString(16).padStart(12, "0")}`,
        delta: 999,
        note: "Written in another tab",
      });

      await scrollToEnd();
      await waitFor(() => expect(rows()).toHaveLength(40));
      await scrollToEnd();
      await waitFor(() => expect(rows()).toHaveLength(45));

      expect(
        screen.queryByText("Written in another tab"),
      ).not.toBeInTheDocument();
      expect(screen.queryByText("+999 added")).not.toBeInTheDocument();
      expect(screen.getByText("No more movements.")).toBeInTheDocument();
    });

    it("starts from the first page again when the view is opened afresh", async () => {
      await openMovements();
      await scrollToEnd();
      await waitFor(() => expect(rows()).toHaveLength(40));

      fireEvent.click(screen.getByText("Levels"));
      await screen.findByText("TS-BASIC-M");
      fireEvent.click(screen.getByText("Movements"));

      await waitFor(() => expect(rows()).toHaveLength(20));
      expect(cursors(api).slice(-1)).toEqual([""]);
    });
  });

  describe("filters", () => {
    it("searches the SKU and the product name, once typing stops, and keeps it in the URL", async () => {
      await openMovements();
      const before = listCalls(api).length;
      const box = screen.getByRole("textbox", {
        name: "Search by SKU or product",
      });

      fireEvent.change(box, { target: { value: "jea" } });
      fireEvent.change(box, { target: { value: "jeans" } });

      await waitFor(() => expect(rows().length).toBeLessThan(20));
      const sent = listCalls(api).slice(before);
      expect(sent).toHaveLength(1);
      expect(sent[0]!.get("cursor")).toBe("");
      expect(JSON.parse(sent[0]!.get("filters")!)).toEqual([
        {
          operator: "or",
          value: [
            { field: "variant.sku", operator: "contains", value: "jeans" },
            { field: "product.name", operator: "contains", value: "jeans" },
          ],
        },
      ]);
      expect(window.location.search).toBe("?q=jeans");
      for (const row of rows()) {
        expect(row).toHaveTextContent("JE-SLIM-32");
      }
    });

    it("filters by reason, several at once", async () => {
      await openMovements();

      fireEvent.mouseDown(screen.getByRole("combobox", { name: "Reason" }));
      for (const label of ["Sale", "Return"]) {
        fireEvent.click(
          await waitFor(() => {
            const option = document.querySelector(
              `.ant-select-item-option[title="${label}"]`,
            );
            expect(option).not.toBeNull();
            return option!;
          }),
        );
      }

      await waitFor(() =>
        expect(
          JSON.parse(listCalls(api).at(-1)!.get("filters") ?? "[]"),
        ).toEqual([
          { field: "reason", operator: "in", value: ["sale", "return"] },
        ]),
      );
      await waitFor(() => {
        for (const row of rows()) {
          expect(row.textContent).toMatch(/Sale|Return/);
        }
      });
      expect(window.location.search).toBe("?reason=sale&reason=return");
    });

    it("shows a variant filter from the URL as a tag, and removing it lists everything", async () => {
      const variant = api.state.stock[1]!.variant;
      renderAt(`/b/BKK/stock/movements?variant=${variant.id}`);
      await screen.findByText("Variant: TS-BASIC-L");

      expect(JSON.parse(listCalls(api)[0]!.get("filters")!)).toEqual([
        { field: "variant.id", operator: "eq", value: variant.id },
      ]);
      expect(
        await screen.findByText("Variant: TS-BASIC-L"),
      ).toBeInTheDocument();
      for (const row of rows()) {
        expect(row).toHaveTextContent("TS-BASIC-L");
      }

      fireEvent.click(
        screen.getByRole("button", { name: "Remove the variant filter" }),
      );

      await waitFor(() =>
        expect(screen.queryByText(/^Variant:/)).not.toBeInTheDocument(),
      );
      expect(window.location.search).toBe("");
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.has("filters")).toBe(false),
      );
    });

    it("asks for the variant's level when no loaded row names its SKU", async () => {
      const variant = api.state.stock[1]!.variant;
      renderAt(`/b/BKK/stock/movements?variant=${variant.id}&q=zzz`);

      await screen.findByText("No movements match your search.");
      expect(
        await screen.findByText("Variant: TS-BASIC-L"),
      ).toBeInTheDocument();
      const lookups = api.calls.filter(
        (call) =>
          call.method === "GET" &&
          /^\/api\/v1\/stock-levels(\?|$)/.test(call.path),
      );
      expect(lookups).toHaveLength(1);
      const query = new URL(lookups[0]!.path, "http://fake.test").searchParams;
      expect(query.get("per_page")).toBe("1");
      expect(JSON.parse(query.get("filters")!)).toEqual([
        { field: "variant.id", operator: "eq", value: variant.id },
      ]);
    });

    it("needs no lookup when a row names the SKU", async () => {
      const variant = api.state.stock[1]!.variant;
      renderAt(`/b/BKK/stock/movements?variant=${variant.id}`);

      await screen.findByText("Variant: TS-BASIC-L");
      expect(
        api.calls.some((call) => call.path.startsWith("/api/v1/stock-levels")),
      ).toBe(false);
    });

    it("says the variant is unknown, never part of its id, when the branch has no level of it", async () => {
      const id = "01990000-0000-7000-8000-00000000dead";
      renderAt(`/b/BKK/stock/movements?variant=${id}`);

      await screen.findByText("No movements match your search.");
      expect(await screen.findByText("Variant: unknown")).toBeInTheDocument();
      expect(screen.queryByText(/01990000/)).not.toBeInTheDocument();
    });

    it("ignores a variant in the URL that is not an id", async () => {
      renderAt("/b/BKK/stock/movements?variant=nope");

      await screen.findByText("+45 added");
      expect(screen.queryByText(/^Variant:/)).not.toBeInTheDocument();
      expect(listCalls(api)[0]!.has("filters")).toBe(false);
    });

    it("opens with the search and reasons the URL names", async () => {
      renderAt("/b/BKK/stock/movements?q=tote&reason=sale");

      await screen.findByText("No movements match your search.");
      expect(
        screen.getByRole("textbox", { name: "Search by SKU or product" }),
      ).toHaveValue("tote");
    });
  });

  describe("states", () => {
    it("says there are no movements", async () => {
      api.state.movements = [];
      renderAt("/b/BKK/stock/movements");

      expect(
        await screen.findByText("No stock movements in this branch yet."),
      ).toBeInTheDocument();
      expect(screen.queryByText("No more movements.")).not.toBeInTheDocument();
      expect(
        screen.queryByRole("button", { name: "Clear search and filters" }),
      ).not.toBeInTheDocument();
    });

    it("says nothing matches, and clears the search and the filters", async () => {
      renderAt("/b/BKK/stock/movements?q=zzz&reason=sale");
      await screen.findByText("No movements match your search.");

      fireEvent.click(
        screen.getByRole("button", { name: "Clear search and filters" }),
      );

      await screen.findByText("+45 added");
      expect(window.location.search).toBe("");
      expect(
        screen.getByRole("textbox", { name: "Search by SKU or product" }),
      ).toHaveValue("");
    });

    it("shows a failure of the first page with Retry, and no table", async () => {
      api.on(list, () => apiError(500, "internal server error"));
      renderAt("/b/BKK/stock/movements");

      expect(
        await screen.findByText("Could not load stock movements."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      api.off(list);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      expect(await screen.findByText("+45 added")).toBeInTheDocument();
    });

    it.each([
      [
        "forbidden",
        () => apiError(403, "forbidden"),
        "You do not have permission to do this.",
      ],
      [
        "too many requests",
        () =>
          apiError(429, "rate limited", undefined, { "Retry-After": "120" }),
        "Too many requests. Try again in 2 minutes.",
      ],
    ])("says the house sentence for %s", async (_, answer, text) => {
      api.on(list, answer);
      renderAt("/b/BKK/stock/movements");

      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(
        screen.queryByText("Could not load stock movements."),
      ).not.toBeInTheDocument();
    });

    it("says the server cannot be reached", async () => {
      api.on(list, () => {
        throw new TypeError("Failed to fetch");
      });
      renderAt("/b/BKK/stock/movements");

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
    });
  });

  describe("phone width", () => {
    it("shows a card for each movement, not a table, and the full note", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/stock/movements");
      await screen.findByText("+45 added");

      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      const card = screen.getByText("Movement number 44").closest("li")!;
      expect(card).toHaveTextContent("JE-SLIM-32");
      expect(card).toHaveTextContent("+44 added");
      expect(card).toHaveTextContent("Transfer");
      expect(card).toHaveTextContent("Movement number 44");
      expect(screen.getAllByRole("listitem")).toHaveLength(20);
      expect(screen.getByRole("button", { name: "Load more" })).toHaveClass(
        "backroom-touch",
      );
      // The Levels / Movements switch is a touch target too.
      expect(screen.getByRole("radiogroup")).toHaveClass("ant-segmented-lg");
    });

    it("puts the change and the reason on one line, and leaves the staff part out when there is none", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/stock/movements");
      await screen.findByText("+45 added");

      // Movement 44 has no staff member; movement 45 has one.
      const bare = screen.getByText("Movement number 44").closest("li")!;
      expect(
        within(bare).getByText("+44 added").parentElement,
      ).toHaveTextContent("+44 added · Transfer");
      expect(bare.textContent).not.toMatch(/·\s*—/);
      const named = screen.getByText("+45 added").closest("li")!;
      expect(named).toHaveTextContent("+45 added · Purchase");
      expect(named).toHaveTextContent("· Owner Example");
    });

    it("gives the variant tag's close button a hit area of at least 32 by 32 px", async () => {
      window.innerWidth = 390;
      renderAt(
        `/b/BKK/stock/movements?variant=${api.state.stock[0]!.variant.id}`,
      );
      await screen.findByText("+45 added");

      const close = screen.getByRole("button", {
        name: "Remove the variant filter",
      });
      expect(close).toHaveStyle({ minWidth: "32px", minHeight: "32px" });
    });

    it("aligns the failed-page alert to the left", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/stock/movements");
      await screen.findByText("+45 added");
      api.on(list, () => apiError(500, "internal server error"));
      fireEvent.click(screen.getByRole("button", { name: "Load more" }));

      const alert = (
        await screen.findByText("Could not load stock movements.")
      ).closest(".ant-alert") as HTMLElement;
      expect(alert).toHaveStyle({ textAlign: "left" });
    });
  });
});
