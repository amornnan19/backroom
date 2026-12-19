import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import dayjs from "dayjs";
import { StrictMode } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import { resetSession } from "../../providers/auth-provider";
import {
  apiError,
  installFakeApi,
  json,
  password,
  seedSuppliers,
  user,
  usedSupplierId,
} from "../../test/fake-api";

const list = "GET /api/v1/suppliers";

function renderAt(path: string, strict = false) {
  window.history.pushState({}, "", path);
  return render(
    strict ? (
      <StrictMode>
        <App />
      </StrictMode>
    ) : (
      <App />
    ),
  );
}

// The supplier names of the table, top to bottom.
function order() {
  return screen
    .getAllByRole("row")
    .slice(1)
    .map((row) =>
      (within(row).getAllByRole("cell")[0]!.textContent ?? "").replace(
        "Deleting…",
        "",
      ),
    );
}

// Moves the fake clock in small steps, so Refine's one-second countdown and
// React get to run in between.
async function advance(ms: number) {
  for (let left = ms; left > 0; left -= 100) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.min(100, left));
    });
  }
}

const noticeCount = () =>
  document.querySelectorAll(".ant-notification-notice").length;

function location() {
  return window.location.pathname + window.location.search;
}

// The list requests the page has sent, as their query parameters.
function listCalls(api: ReturnType<typeof installFakeApi>) {
  return api.calls
    .filter((call) => call.method === "GET")
    .filter((call) => /^\/api\/v1\/suppliers(\?|$)/.test(call.path))
    .map((call) => new URL(call.path, "http://fake.test").searchParams);
}

async function openList(api: ReturnType<typeof installFakeApi>) {
  renderAt("/suppliers");
  await screen.findByRole("heading", { name: "Suppliers" });
  await screen.findByText("Example Textiles Co.");
  return api;
}

// The open drawer with this title. Both drawers stay in the page, closed, and
// antd gives every dialog the same id in tests, so the title is matched by
// text.
function openDrawer(title: string): HTMLElement | undefined {
  return screen
    .queryAllByRole("dialog")
    .find((dialog) => within(dialog).queryByText(title) !== null);
}

async function drawer(title: string) {
  const dialog = await waitFor(() => {
    const found = openDrawer(title);
    expect(found).toBeDefined();
    return found!;
  });
  return within(dialog);
}

// antd's confirm dialog holds its title twice (heading and body).
const confirmTitle = () => screen.queryAllByText("Discard changes?");

async function drawerCloses(title: string) {
  await waitFor(() => expect(openDrawer(title)).toBeUndefined());
}

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

function rowOf(name: string) {
  return screen.getByText(name).closest("tr") as HTMLElement;
}

describe("suppliers", () => {
  let api: ReturnType<typeof installFakeApi>;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("list", () => {
    it("shows the rows, the total and an en dash for an empty cell", async () => {
      await openList(api);

      expect(screen.getByText("4 suppliers")).toBeInTheDocument();
      expect(
        screen.getAllByRole("columnheader").map((cell) => cell.textContent),
      ).toEqual(["Name", "Phone", "Email", "Updated", "Actions"]);
      const row = rowOf("Sample Accessories Ltd.");
      const cells = within(row).getAllByRole("cell");
      expect(cells[0]).toHaveTextContent("Sample Accessories Ltd.");
      expect(cells[1]).toHaveTextContent("–"); // no phone
      expect(cells[2]).toHaveTextContent("orders@accessories.test");
      expect(rowOf("Siam Paper Supply")).toHaveTextContent("––"); // neither
    });

    it("cancels the first list request of a double mount, so one completes", async () => {
      renderAt("/suppliers", true);
      await screen.findByText("Example Textiles Co.");

      const sent = api.fetchMock.mock.calls.filter(
        ([url]) => String(url).split("?")[0] === "/api/v1/suppliers",
      );
      const completed = sent.filter(([, init]) => !init?.signal?.aborted);
      expect(sent.length).toBeGreaterThanOrEqual(1);
      expect(completed).toHaveLength(1);
    });

    it("shows when a row was updated in local time, with the full time on hover", async () => {
      await openList(api);

      const iso = seedSuppliers()[0]!.updated_at;
      const time = within(rowOf("Example Textiles Co.")).getByText(
        dayjs(iso).format("D MMM YYYY, HH:mm"),
      );
      expect(time).toHaveAttribute("title", iso);
    });

    it("says 1 supplier in the singular", async () => {
      renderAt(
        "/suppliers?filters[0][field]=name&filters[0][operator]=contains&filters[0][value]=baan",
      );

      expect(await screen.findByText("1 supplier")).toBeInTheDocument();
      expect(
        screen.queryByText("Example Textiles Co."),
      ).not.toBeInTheDocument();
    });

    it("asks for the first page, 20 rows, by name", async () => {
      await openList(api);

      expect(listCalls(api)[0]!.get("page")).toBe("1");
      expect(listCalls(api)[0]!.get("per_page")).toBe("20");
      expect(listCalls(api)[0]!.get("sort")).toBe("name");
      expect(listCalls(api)[0]!.has("filters")).toBe(false);
    });

    it("sorts a focused header with Space, as a button would", async () => {
      await openList(api);

      fireEvent.keyDown(screen.getByRole("columnheader", { name: "Email" }), {
        key: " ",
      });
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("email"),
      );
    });

    it("sorts by a header click, both ways, and keeps it in the URL", async () => {
      await openList(api);

      fireEvent.click(screen.getByRole("columnheader", { name: "Email" }));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("email"),
      );
      expect(decodeURIComponent(location())).toContain(
        "sorters[0][field]=email",
      );
      expect(decodeURIComponent(location())).toContain("sorters[0][order]=asc");

      fireEvent.click(screen.getByRole("columnheader", { name: "Email" }));
      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-email"),
      );
      expect(decodeURIComponent(location())).toContain(
        "sorters[0][order]=desc",
      );
    });

    it("shows the rows in the order the server sent", async () => {
      await openList(api);
      const firstRow = () => screen.getAllByRole("row")[1]!.textContent ?? "";
      expect(firstRow()).toContain("Baan Suan Textiles");

      // Name is the sorted column: one click turns it around.
      fireEvent.click(screen.getByRole("columnheader", { name: "Name" }));

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-name"),
      );
      await waitFor(() => expect(firstRow()).toContain("Siam Paper Supply"));
    });

    it("does not sort by phone: the API does not allow it", async () => {
      await openList(api);
      fireEvent.click(screen.getByRole("columnheader", { name: "Phone" }));
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(
        listCalls(api).every((query) => query.get("sort") === "name"),
      ).toBe(true);
    });

    it("searches by name once, after typing stops", async () => {
      await openList(api);
      const before = listCalls(api).length;
      const box = screen.getByPlaceholderText("Search by name");

      // Keystrokes with a pause between them, as a person types: a search
      // that fired on every change would send three requests.
      for (const value of ["t", "te", "tex"]) {
        type(box, value);
        await new Promise((resolve) => setTimeout(resolve, 30));
      }
      expect(listCalls(api)).toHaveLength(before); // nothing yet
      await waitFor(() => expect(listCalls(api)).toHaveLength(before + 1));
      await new Promise((resolve) => setTimeout(resolve, 450));

      const sent = listCalls(api).slice(before);
      expect(sent).toHaveLength(1);
      expect(JSON.parse(sent[0]!.get("filters")!)).toEqual([
        { field: "name", operator: "contains", value: "tex" },
      ]);
      expect(await screen.findByText("2 suppliers")).toBeInTheDocument();
      expect(screen.queryByText("Siam Paper Supply")).not.toBeInTheDocument();
      expect(decodeURIComponent(location())).toContain("filters[0][value]=tex");
    });

    it("clears the search with the input's clear control", async () => {
      await openList(api);
      const box = screen.getByPlaceholderText("Search by name");
      type(box, "textiles");
      await screen.findByText("2 suppliers");

      fireEvent.click(document.querySelector(".ant-input-clear-icon")!);

      expect(await screen.findByText("4 suppliers")).toBeInTheDocument();
      expect(box).toHaveValue("");
      expect(listCalls(api).at(-1)!.has("filters")).toBe(false);
    });

    it("starts with the search from the URL in the box", async () => {
      renderAt(
        "/suppliers?filters[0][field]=name&filters[0][operator]=contains&filters[0][value]=siam",
      );

      expect(await screen.findByText("Siam Paper Supply")).toBeInTheDocument();
      expect(screen.getByPlaceholderText("Search by name")).toHaveValue("siam");
    });

    it("changes page", async () => {
      const extra = Array.from({ length: 21 }, (_, i) => ({
        ...seedSuppliers()[0]!,
        id: `0194a8f0-0000-7000-8000-0000000001${String(i).padStart(2, "0")}`,
        name: `Extra supplier ${String(i).padStart(2, "0")}`,
      }));
      api.state.suppliers.push(...extra);
      await openList(api);
      expect(screen.getByText("25 suppliers")).toBeInTheDocument();
      expect(screen.queryByText("Extra supplier 20")).not.toBeInTheDocument();

      fireEvent.click(screen.getByTitle("2"));

      expect(await screen.findByText("Extra supplier 20")).toBeInTheDocument();
      expect(listCalls(api).at(-1)!.get("page")).toBe("2");
      expect(decodeURIComponent(location())).toContain("currentPage=2");
    });

    it("offers 10, 20, 50 and 100 rows a page", async () => {
      await openList(api);

      fireEvent.mouseDown(
        document.querySelector(".ant-pagination-options .ant-select-selector")!,
      );
      const options = await screen.findAllByRole("option");
      expect(options.map((option) => option.textContent)).toEqual([
        "10 / page",
        "20 / page",
        "50 / page",
        "100 / page",
      ]);
    });

    it("shows only the empty state, with one New supplier button, when there is nothing at all", async () => {
      api.state.suppliers = [];
      renderAt("/suppliers");

      expect(await screen.findByText("No suppliers yet.")).toBeInTheDocument();
      expect(
        screen.getAllByRole("button", { name: "New supplier" }),
      ).toHaveLength(1);
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      expect(
        screen.queryByRole("textbox", { name: "Search by name" }),
      ).not.toBeInTheDocument();

      fireEvent.click(screen.getByRole("button", { name: "New supplier" }));
      expect(await drawer("New supplier")).toBeDefined();
    });

    it("says nothing matched the search, with a way to clear it", async () => {
      await openList(api);
      type(screen.getByPlaceholderText("Search by name"), "zzz");

      expect(
        await screen.findByText("No suppliers match “zzz”."),
      ).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Clear search" }));

      expect(await screen.findByText("4 suppliers")).toBeInTheDocument();
      expect(screen.getByPlaceholderText("Search by name")).toHaveValue("");
    });

    it("shows a load failure inline, and Retry loads again", async () => {
      let fail = true;
      api.on(list, () =>
        fail
          ? apiError(500, "internal server error")
          : json(200, { data: seedSuppliers(), total: 4 }),
      );
      renderAt("/suppliers");

      expect(
        await screen.findByText("Could not load suppliers."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      fail = false;
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      expect(
        await screen.findByText("Example Textiles Co."),
      ).toBeInTheDocument();
      expect(
        screen.queryByText("Could not load suppliers."),
      ).not.toBeInTheDocument();
    });

    it("says the server cannot be reached when it does not answer", async () => {
      api.on(list, () => {
        throw new TypeError("Failed to fetch");
      });
      renderAt("/suppliers");

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    });

    it("keeps the rows on screen while the next page loads", async () => {
      await openList(api);
      let release!: () => void;
      const gate = new Promise<void>((resolve) => (release = resolve));
      api.on(list, async () => {
        await gate;
        return json(200, { data: [], total: 0 });
      });

      fireEvent.click(screen.getByRole("columnheader", { name: "Email" }));

      await waitFor(() =>
        expect(document.querySelector(".ant-spin-spinning")).not.toBeNull(),
      );
      expect(screen.getByText("Example Textiles Co.")).toBeInTheDocument();
      release();
    });

    it("goes to the last page when the page asked for is past the end", async () => {
      renderAt("/suppliers?currentPage=9&pageSize=10");

      expect(
        await screen.findByText("Example Textiles Co."),
      ).toBeInTheDocument();
      expect(screen.queryByText("No suppliers yet.")).not.toBeInTheDocument();
      const pages = listCalls(api).map((query) => query.get("page"));
      expect(pages[0]).toBe("9");
      expect(pages.at(-1)).toBe("1");
      expect(screen.getByText("4 suppliers")).toBeInTheDocument();
    });

    it("keeps the rows on screen, with the alert above them, when a load fails", async () => {
      await openList(api);
      api.on(list, () => apiError(500, "internal server error"));

      // A new sort is a new query: the failure must not throw the rows away.
      fireEvent.click(screen.getByRole("columnheader", { name: "Email" }));

      const alert = await screen.findByText("Could not load suppliers.");
      expect(screen.getByText("Example Textiles Co.")).toBeInTheDocument();
      const table = screen.getByRole("table");
      expect(
        alert.compareDocumentPosition(table) & Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
    });

    it("has one main landmark holding one page heading", async () => {
      await openList(api);

      expect(screen.getAllByRole("main")).toHaveLength(1);
      const main = screen.getByRole("main");
      expect(within(main).getAllByRole("heading")).toHaveLength(1);
      expect(
        within(main).getByRole("heading", { name: "Suppliers" }),
      ).toBeInTheDocument();
    });

    it("is reached from the menu", async () => {
      renderAt("/");
      fireEvent.click(await screen.findByRole("link", { name: "Suppliers" }));

      expect(
        await screen.findByRole("heading", { name: "Suppliers" }),
      ).toBeInTheDocument();
      expect(window.location.pathname).toBe("/b/BKK/suppliers");
    });

    it("names the row buttons after the supplier", async () => {
      await openList(api);

      const row = rowOf("Baan Suan Textiles");
      expect(
        within(row).getByRole("button", { name: "Edit Baan Suan Textiles" }),
      ).toBeInTheDocument();
      expect(
        within(row).getByRole("button", { name: "Delete Baan Suan Textiles" }),
      ).toBeInTheDocument();
    });
  });

  describe("phone width", () => {
    async function openPhone() {
      window.innerWidth = 390;
      renderAt("/suppliers");
      await screen.findByText("Example Textiles Co.");
    }

    it("shows a card for each supplier, not a table", async () => {
      await openPhone();

      expect(screen.queryByRole("table")).not.toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "000-000-0001" }),
      ).toHaveAttribute("href", "tel:000-000-0001");
      expect(
        screen.getByRole("link", { name: "sales@textiles.test" }),
      ).toHaveAttribute("href", "mailto:sales@textiles.test");
      // Nothing for a phone or email the supplier does not have.
      const card = screen.getByText("Siam Paper Supply").closest("li")!;
      expect(within(card).queryByRole("link")).not.toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: "Edit Example Textiles Co." }),
      ).toHaveTextContent("Edit");
      expect(
        screen.getByRole("button", { name: "Delete Example Textiles Co." }),
      ).toHaveTextContent("Delete");
      expect(screen.getByText("4 suppliers")).toBeInTheDocument();
    });

    it("sorts through the Sort by select", async () => {
      await openPhone();

      fireEvent.mouseDown(screen.getByLabelText("Sort by"));
      fireEvent.click(
        await waitFor(() => {
          const option = document.querySelector(
            '.ant-select-item-option[title="Recently updated"]',
          );
          expect(option).not.toBeNull();
          return option!;
        }),
      );

      await waitFor(() =>
        expect(listCalls(api).at(-1)!.get("sort")).toBe("-updated_at"),
      );
    });
  });

  describe("create", () => {
    async function openCreate() {
      await openList(api);
      fireEvent.click(
        screen.getAllByRole("button", { name: "New supplier" })[0]!,
      );
      return drawer("New supplier");
    }

    it("asks for a name and does not send an empty form", async () => {
      const form = await openCreate();

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(await form.findByText("Name is required.")).toBeInTheDocument();
      expect(api.called("POST /api/v1/suppliers")).toHaveLength(0);
    });

    it("refuses a name over 200 characters", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "a".repeat(201));

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("Name must be at most 200 characters."),
      ).toBeInTheDocument();
      expect(api.called("POST /api/v1/suppliers")).toHaveLength(0);
    });

    it("puts the API's message about the email on the email field", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "New Supplier");
      type(form.getByLabelText("Email"), "a@@b");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("Must be a valid email address."),
      ).toBeInTheDocument();
      expect(api.called("POST /api/v1/suppliers")).toHaveLength(1);
      // The drawer stays open with what was typed.
      expect(form.getByLabelText("Name")).toHaveValue("New Supplier");
      expect(screen.queryByText("Supplier created.")).not.toBeInTheDocument();
    });

    it("creates the supplier, closes the drawer, tells the user and reloads the list", async () => {
      const form = await openCreate();
      const before = listCalls(api).length;
      type(form.getByLabelText("Name"), "  Chiang Mai Cotton ");
      type(form.getByLabelText("Email"), "orders@cotton.test");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(await screen.findByText("Supplier created.")).toBeInTheDocument();
      const [post] = api.called("POST /api/v1/suppliers");
      // A blank phone is left out; the name is trimmed.
      expect(post!.body).toEqual({
        name: "Chiang Mai Cotton",
        email: "orders@cotton.test",
      });
      expect(post!.headers.get("X-CSRF-Token")).toBe("test-csrf-token");
      expect(await screen.findByText("Chiang Mai Cotton")).toBeInTheDocument();
      expect(listCalls(api).length).toBeGreaterThan(before);
      expect(screen.getByText("5 suppliers")).toBeInTheDocument();
      await drawerCloses("New supplier");
      expect(location()).toMatch(/^\/b\/BKK\/suppliers/);
    });

    it("opens empty again after a supplier was created", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "Chiang Mai Cotton");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await screen.findByText("Supplier created.");
      await drawerCloses("New supplier");

      fireEvent.click(
        screen.getAllByRole("button", { name: "New supplier" })[0]!,
      );

      expect((await drawer("New supplier")).getByLabelText("Name")).toHaveValue(
        "",
      );
    });

    it("shows the API's message for a 403 and keeps the user signed in", async () => {
      api.on("POST /api/v1/suppliers", () => apiError(403, "forbidden"));
      const form = await openCreate();
      type(form.getByLabelText("Name"), "New Supplier");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await screen.findByText("You do not have permission to do this."),
      ).toBeInTheDocument();
      expect(location()).toMatch(/^\/b\/BKK\/suppliers/);
      expect(form.getByLabelText("Name")).toHaveValue("New Supplier");
    });

    it("ends at the login page when a save answers 401", async () => {
      api.on("POST /api/v1/suppliers", () =>
        apiError(401, "authentication required"),
      );
      const form = await openCreate();
      type(form.getByLabelText("Name"), "New Supplier");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fsuppliers/,
      );
    });
  });

  describe("drawer", () => {
    async function openCreate() {
      await openList(api);
      fireEvent.click(
        screen.getAllByRole("button", { name: "New supplier" })[0]!,
      );
      return drawer("New supplier");
    }

    it("puts the cursor in Name when it opens", async () => {
      const form = await openCreate();

      await waitFor(() => expect(form.getByLabelText("Name")).toHaveFocus());
    });

    it("saves on Enter", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "Enter Supplier");

      fireEvent.keyDown(form.getByLabelText("Name"), { key: "Enter" });

      expect(await screen.findByText("Supplier created.")).toBeInTheDocument();
      expect(api.called("POST /api/v1/suppliers")).toHaveLength(1);
    });

    it("does not save on Enter while an input method is composing", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "Enter Supplier");

      fireEvent.keyDown(form.getByLabelText("Name"), {
        key: "Enter",
        isComposing: true,
      });
      await new Promise((resolve) => setTimeout(resolve, 50));

      expect(api.called("POST /api/v1/suppliers")).toHaveLength(0);
    });

    it("logs no useForm warning when the list loads or an edit opens", async () => {
      const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
      const error = vi.spyOn(console, "error").mockImplementation(() => {});
      try {
        await openList(api);
        fireEvent.click(
          screen.getByRole("button", { name: "Edit Example Textiles Co." }),
        );
        const form = await drawer("Edit supplier");
        await waitFor(() =>
          expect(form.getByLabelText("Name")).toHaveValue(
            "Example Textiles Co.",
          ),
        );

        const logged = [...warn.mock.calls, ...error.mock.calls].map((call) =>
          call.map(String).join(" "),
        );
        expect(logged.filter((line) => line.includes("[useForm]"))).toEqual([]);
      } finally {
        warn.mockRestore();
        error.mockRestore();
      }
    });

    it("asks the browser before the tab is closed while the form has changes", async () => {
      const form = await openCreate();
      const unload = () => {
        const event = new Event("beforeunload", { cancelable: true });
        window.dispatchEvent(event);
        return event.defaultPrevented;
      };
      expect(unload()).toBe(false);

      type(form.getByLabelText("Name"), "Half typed");

      await waitFor(() => expect(unload()).toBe(true));
      type(form.getByLabelText("Name"), "");
      await waitFor(() => expect(unload()).toBe(false));
    });

    it("clears an error the API put on a field when the field changes", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "New Supplier");
      type(form.getByLabelText("Email"), "a@@b");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await form.findByText("Must be a valid email address.");

      type(form.getByLabelText("Email"), "a@b.test");

      await waitFor(() =>
        expect(
          form.queryByText("Must be a valid email address."),
        ).not.toBeInTheDocument(),
      );
    });

    it("clears an error the API put on a field before the next submit", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "New Supplier");
      type(form.getByLabelText("Email"), "a@@b");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await form.findByText("Must be a valid email address.");
      // The next answer is a failure that names no field.
      api.on("POST /api/v1/suppliers", () => apiError(500, "boom"));

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await screen.findByText("Could not save the supplier. Try again."),
      ).toBeInTheDocument();
      // (the message leaves with a short animation)
      await waitFor(() =>
        expect(
          form.queryByText("Must be a valid email address."),
        ).not.toBeInTheDocument(),
      );
    });
  });

  describe("close", () => {
    async function openCreate() {
      await openList(api);
      fireEvent.click(
        screen.getAllByRole("button", { name: "New supplier" })[0]!,
      );
      return drawer("New supplier");
    }

    it("closes a form nobody typed in without asking", async () => {
      const form = await openCreate();

      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      await drawerCloses("New supplier");
      expect(confirmTitle()).toHaveLength(0);
    });

    it("asks before closing a form with changes, and Keep editing keeps them", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "Half typed");

      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      await waitFor(() => expect(confirmTitle().length).toBeGreaterThan(0));
      fireEvent.click(screen.getByRole("button", { name: "Keep editing" }));
      expect(openDrawer("New supplier")).toBeDefined();
      expect(form.getByLabelText("Name")).toHaveValue("Half typed");
    });

    it("Discard closes it, and the next form is empty", async () => {
      const form = await openCreate();
      type(form.getByLabelText("Name"), "Half typed");
      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      fireEvent.click(await screen.findByRole("button", { name: "Discard" }));

      await drawerCloses("New supplier");
      fireEvent.click(
        screen.getAllByRole("button", { name: "New supplier" })[0]!,
      );
      expect((await drawer("New supplier")).getByLabelText("Name")).toHaveValue(
        "",
      );
    });
  });

  describe("edit", () => {
    async function openEdit(name = "Example Textiles Co.") {
      await openList(api);
      fireEvent.click(screen.getByRole("button", { name: `Edit ${name}` }));
      const form = await drawer("Edit supplier");
      await waitFor(() =>
        expect(form.getByLabelText("Name")).toHaveValue(name),
      );
      return form;
    }

    it("fills the form from the record", async () => {
      const form = await openEdit();

      expect(form.getByLabelText("Phone")).toHaveValue("000-000-0001");
      expect(form.getByLabelText("Email")).toHaveValue("sales@textiles.test");
      expect(form.getByLabelText("Email")).toHaveAttribute("type", "email");
    });

    it("sends only what changed, and the version", async () => {
      const form = await openEdit();
      type(form.getByLabelText("Phone"), "000-111-2222");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(await screen.findByText("Supplier saved.")).toBeInTheDocument();
      const [patch] = api.called("PATCH /api/v1/suppliers/" + usedSupplierId);
      expect(patch!.body).toEqual({ version: 1, phone: "000-111-2222" });
      expect(
        await within(rowOf("Example Textiles Co.")).findByText("000-111-2222"),
      ).toBeInTheDocument();
      expect(api.state.suppliers[0]!.version).toBe(2);
    });

    it("clears a field that was emptied", async () => {
      const form = await openEdit();
      type(form.getByLabelText("Phone"), "");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await screen.findByText("Supplier saved.");
      const [patch] = api.called("PATCH /api/v1/suppliers/" + usedSupplierId);
      expect(patch!.body).toEqual({ version: 1, phone: null });
    });

    it("sends nothing when nothing changed", async () => {
      const form = await openEdit();

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await drawerCloses("Edit supplier");
      expect(
        api.called("PATCH /api/v1/suppliers/" + usedSupplierId),
      ).toHaveLength(0);
    });

    it("asks before closing an edit with changes", async () => {
      const form = await openEdit();
      type(form.getByLabelText("Name"), "Renamed");

      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      await waitFor(() => expect(confirmTitle().length).toBeGreaterThan(0));
    });

    it("says inside the drawer that someone else changed the supplier, and keeps the typing until the user reloads", async () => {
      const form = await openEdit();
      // Someone else saves first.
      const stored = api.state.suppliers[0]!;
      stored.version = 2;
      stored.name = "Changed Elsewhere";
      type(form.getByLabelText("Phone"), "000-999-9999");
      const before = listCalls(api).length;

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("This supplier was changed by someone else."),
      ).toBeInTheDocument();
      expect(
        form.getByText(
          "Reload to see the latest version. Your unsaved changes will be lost.",
        ),
      ).toBeInTheDocument();
      // An alert in the drawer, not a notification that fades.
      expect(noticeCount()).toBe(0);
      expect(form.getByLabelText("Phone")).toHaveValue("000-999-9999");
      expect(form.getByLabelText("Name")).toHaveValue("Example Textiles Co.");

      fireEvent.click(form.getByRole("button", { name: "Reload" }));

      await waitFor(() =>
        expect(form.getByLabelText("Name")).toHaveValue("Changed Elsewhere"),
      );
      expect(form.getByLabelText("Phone")).toHaveValue("000-000-0001");
      expect(
        form.queryByText("This supplier was changed by someone else."),
      ).not.toBeInTheDocument();
      // The list behind it shows the latest too.
      await waitFor(() =>
        expect(listCalls(api).length).toBeGreaterThan(before),
      );
      expect(await screen.findByText("Changed Elsewhere")).toBeInTheDocument();

      // Saved again, with the version it reloaded.
      type(form.getByLabelText("Phone"), "000-999-9999");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await screen.findByText("Supplier saved.");
      const patches = api.called("PATCH /api/v1/suppliers/" + usedSupplierId);
      expect(patches.map((call) => call.body)).toEqual([
        { version: 1, phone: "000-999-9999" },
        { version: 2, phone: "000-999-9999" },
      ]);
    });

    it("says so when the supplier is gone", async () => {
      const form = await openEdit();
      api.state.suppliers = api.state.suppliers.filter(
        (row) => row.id !== usedSupplierId,
      );
      type(form.getByLabelText("Phone"), "000-999-9999");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await screen.findByText("This supplier no longer exists."),
      ).toBeInTheDocument();
      await drawerCloses("Edit supplier");
    });

    it("ends at the login page when the save answers 401", async () => {
      const form = await openEdit();
      api.on("PATCH /api/v1/suppliers/" + usedSupplierId, () =>
        apiError(401, "authentication required"),
      );
      type(form.getByLabelText("Phone"), "000-999-9999");

      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fsuppliers/,
      );
    });

    it("shows a record that cannot be loaded with a Retry", async () => {
      await openList(api);
      let fail = true;
      api.on("GET /api/v1/suppliers/" + usedSupplierId, () =>
        fail
          ? apiError(500, "internal server error")
          : json(200, { data: api.state.suppliers[0] }),
      );

      fireEvent.click(
        screen.getByRole("button", { name: "Edit Example Textiles Co." }),
      );
      const form = await drawer("Edit supplier");
      expect(
        await form.findByText("Could not load this supplier."),
      ).toBeInTheDocument();
      expect(form.getByRole("button", { name: "Save" })).toBeDisabled();
      fail = false;
      fireEvent.click(form.getByRole("button", { name: "Retry" }));

      await waitFor(() =>
        expect(form.getByLabelText("Name")).toHaveValue("Example Textiles Co."),
      );
    });
  });

  describe("delete", () => {
    // The undo window is 5 seconds. Fake timers move it along; real time still
    // flows, so the page's own waits keep working.
    function useClock() {
      vi.useFakeTimers({ shouldAdvanceTime: true });
    }

    const baan = "Baan Suan Textiles";
    const sample = "Sample Accessories Ltd.";
    const deleteCalls = (id: string) =>
      api.called("DELETE /api/v1/suppliers/" + id);

    function clickDelete(name: string) {
      fireEvent.click(screen.getByRole("button", { name: `Delete ${name}` }));
    }

    it("keeps the row where it is, dimmed, with Deleting… and an Undo button", async () => {
      useClock();
      await openList(api);
      const before = order();
      const row = rowOf(sample);

      clickDelete(sample);

      await within(row).findByText("Deleting…");
      expect(order()).toEqual(before);
      expect(row).toHaveClass("backroom-pending");
      expect(
        within(row).getByRole("button", {
          name: `Undo deleting ${sample}`,
        }),
      ).toHaveTextContent("Undo");
      expect(
        within(row).queryByRole("button", { name: `Delete ${sample}` }),
      ).not.toBeInTheDocument();
      expect(
        within(row).queryByRole("button", { name: `Edit ${sample}` }),
      ).not.toBeInTheDocument();
      // The rows below have not moved either.
      expect(rowOf("Siam Paper Supply")).not.toHaveClass("backroom-pending");
      expect(deleteCalls(api.state.suppliers[1]!.id)).toHaveLength(0);
    });

    it("shows a card being deleted dimmed, with Undo in it", async () => {
      useClock();
      window.innerWidth = 390;
      renderAt("/suppliers");
      await screen.findByText("Example Textiles Co.");

      fireEvent.click(
        screen.getByRole("button", { name: "Delete Baan Suan Textiles" }),
      );

      const card = screen.getByText("Baan Suan Textiles").closest("li")!;
      expect(card).toHaveTextContent("Deleting…");
      expect(
        within(card).getByRole("button", {
          name: "Undo deleting Baan Suan Textiles",
        }),
      ).toBeInTheDocument();
      expect(
        within(card).queryByRole("button", { name: /^Delete / }),
      ).not.toBeInTheDocument();
    });

    it("sends no DELETE at all when the user undoes it in time", async () => {
      useClock();
      await openList(api);
      const id = api.state.suppliers[2]!.id;
      const before = order();
      clickDelete(baan);
      await screen.findByRole("button", { name: `Undo deleting ${baan}` });

      fireEvent.click(
        screen.getByRole("button", { name: `Undo deleting ${baan}` }),
      );
      await advance(7000);

      expect(
        await screen.findByRole("button", { name: `Delete ${baan}` }),
      ).toBeInTheDocument();
      expect(order()).toEqual(before);
      expect(deleteCalls(id)).toHaveLength(0);
      expect(api.state.suppliers).toHaveLength(4);
      expect(screen.queryByText("Deleting…")).not.toBeInTheDocument();
      expect(noticeCount()).toBe(0);
    });

    it("takes Undo away before the window ends, so it cannot meet a request that has left", async () => {
      useClock();
      await openList(api);
      const id = api.state.suppliers[2]!.id;
      let release!: () => void;
      const gate = new Promise<void>((resolve) => (release = resolve));
      api.on("DELETE /api/v1/suppliers/" + id, async () => {
        await gate;
        const [gone] = api.state.suppliers.splice(2, 1);
        return json(200, { data: gone });
      });
      const undoButton = () =>
        screen.queryByRole("button", { name: `Undo deleting ${baan}` });
      clickDelete(baan);
      await screen.findByRole("button", { name: `Undo deleting ${baan}` });

      // Just before the Undo is taken away: still there, no request.
      await advance(4300);
      expect(undoButton()).toBeInTheDocument();
      expect(deleteCalls(id)).toHaveLength(0);

      // Past it, before the window is over: no Undo, a spinner, no request.
      await advance(400);
      expect(undoButton()).not.toBeInTheDocument();
      expect(
        screen.getByRole("status", { name: `Deleting ${baan}` }),
      ).toBeInTheDocument();
      expect(deleteCalls(id)).toHaveLength(0);

      // After the window: the request has left, and the spinner stays until
      // it answers.
      await advance(1500);
      await waitFor(() => expect(deleteCalls(id)).toHaveLength(1));
      expect(undoButton()).not.toBeInTheDocument();
      expect(
        screen.getByRole("status", { name: `Deleting ${baan}` }),
      ).toBeInTheDocument();
      expect(screen.getByText(baan)).toBeInTheDocument();

      release();
      expect(await screen.findByText(`Deleted “${baan}”.`)).toBeInTheDocument();
      expect(await screen.findByText("3 suppliers")).toBeInTheDocument();
      await waitFor(() =>
        expect(screen.queryByText(baan, { selector: "td, td *" })).toBeNull(),
      );
      const [call] = deleteCalls(id);
      expect(call!.headers.get("X-CSRF-Token")).toBe("test-csrf-token");
    });

    it("lets two rows wait at once, each with its own window", async () => {
      useClock();
      await openList(api);
      const baanId = api.state.suppliers[2]!.id;
      const sampleId = api.state.suppliers[1]!.id;
      clickDelete(baan);
      await advance(2000);
      clickDelete(sample);
      await screen.findByRole("button", { name: `Undo deleting ${sample}` });

      // The first is undone; the second goes on alone.
      fireEvent.click(
        screen.getByRole("button", { name: `Undo deleting ${baan}` }),
      );
      await advance(7000);

      await waitFor(() => expect(deleteCalls(sampleId)).toHaveLength(1));
      expect(deleteCalls(baanId)).toHaveLength(0);
      expect(
        await screen.findByText(`Deleted “${sample}”.`),
      ).toBeInTheDocument();
      expect(await screen.findByText("3 suppliers")).toBeInTheDocument();
      expect(screen.getByText(baan)).toBeInTheDocument();
      expect(screen.queryByText(sample)).not.toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: `Delete ${baan}` }),
      ).toBeInTheDocument();
    });

    it("says why when the supplier is in use, and puts the row back", async () => {
      useClock();
      await openList(api);
      clickDelete("Example Textiles Co.");
      await screen.findByText("Deleting…");

      await advance(6500);

      expect(
        await screen.findByText("Cannot delete supplier"),
      ).toBeInTheDocument();
      expect(
        screen.getByText("“Example Textiles Co.” is used by a purchase order."),
      ).toBeInTheDocument();
      expect(deleteCalls(usedSupplierId)).toHaveLength(1);
      expect(
        await screen.findByRole("button", {
          name: "Delete Example Textiles Co.",
        }),
      ).toBeInTheDocument();
      expect(screen.queryByText("Deleting…")).not.toBeInTheDocument();
      expect(screen.getByText("4 suppliers")).toBeInTheDocument();
    });

    it("does not call another 409 an in-use supplier", async () => {
      useClock();
      api.on("DELETE /api/v1/suppliers/" + usedSupplierId, () =>
        apiError(409, "please retry"),
      );
      await openList(api);
      clickDelete("Example Textiles Co.");
      await screen.findByText("Deleting…");

      await advance(6500);

      expect(
        await screen.findByText("Could not delete supplier"),
      ).toBeInTheDocument();
      expect(screen.getByText("Try again.")).toBeInTheDocument();
      expect(
        screen.queryByText(/used by a purchase order/),
      ).not.toBeInTheDocument();
    });

    it("refreshes the list without a word when the supplier was already gone", async () => {
      useClock();
      api.on("DELETE /api/v1/suppliers/" + usedSupplierId, () => {
        api.state.suppliers = api.state.suppliers.filter(
          (row) => row.id !== usedSupplierId,
        );
        return apiError(404, "not found");
      });
      await openList(api);
      const before = listCalls(api).length;
      clickDelete("Example Textiles Co.");
      await screen.findByText("Deleting…");

      await advance(6500);

      await waitFor(() =>
        expect(listCalls(api).length).toBeGreaterThan(before),
      );
      expect(await screen.findByText("3 suppliers")).toBeInTheDocument();
      expect(
        screen.queryByText("Example Textiles Co."),
      ).not.toBeInTheDocument();
      expect(noticeCount()).toBe(0);
    });

    it("ends at the login page when the delete answers 401", async () => {
      useClock();
      api.on("DELETE /api/v1/suppliers/" + usedSupplierId, () =>
        apiError(401, "authentication required"),
      );
      await openList(api);
      clickDelete("Example Textiles Co.");
      await screen.findByText("Deleting…");

      await advance(6500);

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fsuppliers/,
      );
    });

    it("lands on the previous page when the only row of the last page is deleted", async () => {
      useClock();
      api.state.suppliers.push(
        ...Array.from({ length: 17 }, (_, i) => ({
          ...seedSuppliers()[0]!,
          id: `0194a8f0-0000-7000-8000-0000000001${String(i).padStart(2, "0")}`,
          name: `Extra supplier ${String(i).padStart(2, "0")}`,
        })),
      );
      renderAt("/suppliers?currentPage=2&pageSize=20");
      await screen.findByText("Siam Paper Supply");
      expect(screen.getByText("21 suppliers")).toBeInTheDocument();

      clickDelete("Siam Paper Supply");
      await screen.findByText("Deleting…");
      // The page does not move while the row is waiting.
      await advance(3000);
      expect(screen.getByText("Siam Paper Supply")).toBeInTheDocument();
      await advance(4000);

      expect(
        await screen.findByText("Deleted “Siam Paper Supply”."),
      ).toBeInTheDocument();
      expect(await screen.findByText("Baan Suan Textiles")).toBeInTheDocument();
      expect(screen.queryByText("No suppliers yet.")).not.toBeInTheDocument();
      expect(listCalls(api).at(-1)!.get("page")).toBe("1");
      expect(screen.getByText("20 suppliers")).toBeInTheDocument();
    });
  });

  describe.each([
    ["without StrictMode", false],
    ["with StrictMode", true],
  ])("session %s", (_label, strict) => {
    async function signInAgain() {
      fireEvent.change(await screen.findByLabelText("Email"), {
        target: { value: user.email },
      });
      fireEvent.change(screen.getByLabelText("Password"), {
        target: { value: password },
      });
      fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
    }

    it("ends at the login page when the list answers 401", async () => {
      api.on(list, () => apiError(401, "authentication required"));
      renderAt("/suppliers", strict);

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fsuppliers/,
      );
      expect(
        screen.queryByText("Could not load suppliers."),
      ).not.toBeInTheDocument();
    });

    it("stays signed in after signing in again when a save found the session expired", async () => {
      renderAt("/suppliers", strict);
      await screen.findByText("Example Textiles Co.");
      fireEvent.click(
        screen.getByRole("button", { name: "Edit Example Textiles Co." }),
      );
      const form = await drawer("Edit supplier");
      await waitFor(() =>
        expect(form.getByLabelText("Name")).toHaveValue("Example Textiles Co."),
      );
      // The session ends: the save, and every request after it, answers 401.
      api.on("PATCH /api/v1/suppliers/" + usedSupplierId, () => {
        api.state.signedIn = false;
        return apiError(401, "authentication required");
      });
      type(form.getByLabelText("Phone"), "000-999-9999");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fsuppliers/,
      );

      const logouts = api.called("POST /api/v1/auth/logout").length;
      await signInAgain();

      expect(
        await screen.findByRole("heading", { name: "Suppliers" }),
      ).toBeInTheDocument();
      expect(
        await screen.findByText("Example Textiles Co."),
      ).toBeInTheDocument();
      // Give a second sign-out the time it would need.
      await new Promise((resolve) => setTimeout(resolve, 300));
      expect(location()).toMatch(/^\/b\/BKK\/suppliers/);
      expect(api.called("POST /api/v1/auth/logout")).toHaveLength(logouts);
      expect(
        screen.queryByRole("button", { name: "Sign in" }),
      ).not.toBeInTheDocument();
    });

    it("shows nothing the first session loaded before the next one's list arrives", async () => {
      renderAt("/suppliers", strict);
      await screen.findByText("Example Textiles Co.");
      fireEvent.click(
        await screen.findByRole("button", { name: /Account menu/ }),
      );
      fireEvent.click(await screen.findByText("Sign out"));
      await screen.findByRole("button", { name: "Sign in" });

      // Another user: another list, slow to arrive.
      api.state.suppliers = [
        { ...seedSuppliers()[2]!, name: "Second User Supplies" },
      ];
      let release!: () => void;
      const gate = new Promise<void>((resolve) => (release = resolve));
      api.on(list, async () => {
        await gate;
        return json(200, { data: api.state.suppliers, total: 1 });
      });
      await signInAgain();
      fireEvent.click(await screen.findByRole("link", { name: "Suppliers" }));
      await screen.findByRole("heading", { name: "Suppliers" });
      await new Promise((resolve) => setTimeout(resolve, 100));

      expect(
        screen.queryByText("Example Textiles Co."),
      ).not.toBeInTheDocument();
      expect(screen.queryByText("Baan Suan Textiles")).not.toBeInTheDocument();
      release();
      expect(
        await screen.findByText("Second User Supplies"),
      ).toBeInTheDocument();
    });
  });
});
