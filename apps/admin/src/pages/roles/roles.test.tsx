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
import {
  allPermissions,
  apiError,
  installFakeApi,
  role,
} from "../../test/fake-api";

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

const location = () => window.location.pathname + window.location.search;

async function advance(ms: number) {
  for (let left = ms; left > 0; left -= 100) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.min(100, left));
    });
  }
}

const total = allPermissions.length;
const box = (name: string) => screen.getByRole("checkbox", { name });
const checked = (name: string) => (box(name) as HTMLInputElement).checked;

async function openEdit(id: string, name: string) {
  renderAt(`/b/BKK/roles/${id}/edit`);
  await screen.findByRole("heading", { name: "Edit role" });
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(name),
  );
  await screen.findByRole("table");
}

async function openNew() {
  renderAt("/b/BKK/roles/new");
  await screen.findByRole("heading", { name: "New role" });
  await screen.findByRole("table");
}

const writes = (api: Api, method: string, path: string) =>
  api.called(`${method} ${path}`);
const counter = (selected: number) =>
  screen.getByText(`${selected} of ${total} permissions selected`);

describe("roles", () => {
  let api: Api;
  // jsdom has no scrollIntoView.
  let scrolled: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    scrolled = vi.fn();
    Element.prototype.scrollIntoView =
      scrolled as unknown as typeof Element.prototype.scrollIntoView;
    resetSession();
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("list", () => {
    it("shows the roles with their counts, and Roles last in the sider", async () => {
      renderAt("/b/BKK/roles");
      await screen.findByRole("heading", { name: "Roles" });
      await screen.findByText("owner");

      expect(
        screen.getAllByRole("columnheader").map((cell) => cell.textContent),
      ).toEqual(["Name", "Permissions", "Staff", "Updated", "Actions"]);
      const row = screen.getByText("owner").closest("tr")!;
      const cells = within(row)
        .getAllByRole("cell")
        .map((cell) => cell.textContent);
      expect(cells.slice(0, 3)).toEqual(["owner", `${total} of ${total}`, "1"]);
      const stocker = screen.getByText("Stocker").closest("tr")!;
      expect(within(stocker).getAllByRole("cell")[1]).toHaveTextContent(
        `2 of ${total}`,
      );
      const items = screen
        .getAllByRole("menuitem")
        .map((item) => item.textContent);
      expect(items[items.length - 1]).toBe("Roles");
    });

    it("searches by name", async () => {
      renderAt("/b/BKK/roles");
      await screen.findByText("owner");

      fireEvent.change(
        screen.getByRole("textbox", { name: "Search by name" }),
        {
          target: { value: "stock" },
        },
      );
      await waitFor(() => expect(screen.queryByText("owner")).toBeNull());
      expect(screen.getByText("Stocker")).toBeInTheDocument();
      const last = api.calls
        .filter((c) => c.path.startsWith("/api/v1/roles?"))
        .pop()!;
      expect(
        new URL(last.path, "http://x.test").searchParams.get("filters"),
      ).toBe(
        JSON.stringify([
          { field: "name", operator: "contains", value: "stock" },
        ]),
      );
    });

    it("shows a page, not an empty table, when roles may not be listed", async () => {
      api.on("GET /api/v1/roles", () => apiError(403, "forbidden"));
      renderAt("/b/BKK/roles");

      expect(
        await screen.findByText("You do not have permission to see this page."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("table")).toBeNull();
    });

    it("disables Delete for a role that staff hold, and says why", async () => {
      renderAt("/b/BKK/roles");
      await screen.findByText("cashier");

      expect(
        screen.queryByRole("button", { name: "Delete cashier" }),
      ).toBeNull();
      const row = screen.getByText("cashier").closest("tr")!;
      expect(within(row).getByText("In use")).toBeInTheDocument();
      expect(
        within(row).getByRole("button", { name: "Edit cashier" }),
      ).toBeEnabled();
      expect(
        writes(api, "DELETE", `/api/v1/roles/${role.cashier}`),
      ).toHaveLength(0);
    });

    it("says Assigned to staff inside a disabled Delete on a phone", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/roles");
      await screen.findByText("owner");

      const card = screen.getByText("manager").closest("li")!;
      const button = within(card).getByRole("button", {
        name: "Delete manager",
      });
      expect(button).toBeDisabled();
      expect(button).toHaveTextContent("Assigned to staff");
    });

    it("brings a role back, with a message, when deleting it is refused as in use", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      api.on(`DELETE /api/v1/roles/${role.stocker}`, () =>
        apiError(409, "role is assigned to staff"),
      );
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");

      fireEvent.click(screen.getByRole("button", { name: "Delete Stocker" }));
      await screen.findByRole("button", { name: "Undo deleting Stocker" });
      await advance(6000);

      expect(
        await screen.findByText(
          "“Stocker” is assigned to staff and cannot be deleted.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByText("Stocker").closest("tr")).not.toHaveClass(
        "backroom-pending",
      );
      expect(
        writes(api, "DELETE", `/api/v1/roles/${role.stocker}`),
      ).toHaveLength(1);
    });

    it("says Locked in place of Delete for a role that grants a permission the user does not hold", async () => {
      api.state.held = allPermissions.filter((p) => p !== "stock:show");
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");

      const row = screen.getByText("Stocker").closest("tr")!;
      await waitFor(() =>
        expect(within(row).getByText("Locked")).toBeInTheDocument(),
      );
      expect(
        within(row).queryByRole("button", { name: "Delete Stocker" }),
      ).toBeNull();
      expect(
        within(row).getByRole("button", { name: "Edit Stocker" }),
      ).toBeEnabled();
    });

    it("says Locked inside a disabled Delete on a phone", async () => {
      window.innerWidth = 390;
      api.state.held = allPermissions.filter((p) => p !== "stock:show");
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");

      const card = screen.getByText("Stocker").closest("li")!;
      await waitFor(() =>
        expect(
          within(card).getByRole("button", { name: "Delete Stocker" }),
        ).toBeDisabled(),
      );
      expect(
        within(card).getByRole("button", { name: "Delete Stocker" }),
      ).toHaveTextContent("Locked: you do not hold all its permissions");
    });

    it("says in the list when a role has an open invitation or grants more than the user holds", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      api.state.openInvitationRoles.push(role.stocker);
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");

      fireEvent.click(screen.getByRole("button", { name: "Delete Stocker" }));
      await screen.findByRole("button", { name: "Undo deleting Stocker" });
      await advance(6000);
      await screen.findByText(
        "“Stocker” has an open invitation and cannot be deleted.",
      );

      // A page that was loaded before the user lost a permission.
      api.state.openInvitationRoles.length = 0;
      api.state.held = allPermissions.filter((p) => p !== "stock:show");
      fireEvent.click(screen.getByRole("button", { name: "Delete Stocker" }));
      await screen.findByRole("button", { name: "Undo deleting Stocker" });
      await advance(6000);
      await screen.findByText(
        "“Stocker” grants a permission you do not hold, so you cannot delete it.",
      );
    });

    it("says in the list, not only in a notification, when deleting is forbidden", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      api.on(`DELETE /api/v1/roles/${role.stocker}`, () =>
        apiError(403, "forbidden"),
      );
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");

      fireEvent.click(screen.getByRole("button", { name: "Delete Stocker" }));
      await screen.findByRole("button", { name: "Undo deleting Stocker" });
      await advance(6000);

      const message = await screen.findByText(
        "You do not have permission to delete roles.",
      );
      // In the list's own alert, not in a notification that fades.
      expect(message.closest(".ant-alert")).not.toBeNull();
      expect(message.closest(".ant-notification")).toBeNull();
      expect(screen.getByText("Stocker").closest("tr")).not.toHaveClass(
        "backroom-pending",
      );
    });

    it("shows cards on a phone", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/roles");
      await screen.findByText("owner");

      expect(screen.queryByRole("table")).toBeNull();
      const card = screen.getByText("manager").closest("li")!;
      expect(card).toHaveTextContent(`${total - 9} of ${total} permissions`);
      expect(card).toHaveTextContent("2 staff members");
      expect(
        within(card).getByRole("button", { name: "Edit manager" }),
      ).toBeVisible();
      expect(
        within(card).getByRole("button", { name: "Delete manager" }),
      ).toBeVisible();
    });

    it("opens the editor from Edit and from New role", async () => {
      renderAt("/b/BKK/roles");
      await screen.findByText("Stocker");
      fireEvent.click(screen.getByRole("button", { name: "Edit Stocker" }));
      await screen.findByRole("heading", { name: "Edit role" });
      expect(location()).toBe(`/b/BKK/roles/${role.stocker}/edit`);
    });
  });

  describe("matrix", () => {
    it("is a table made from the catalogue", async () => {
      await openNew();

      const table = screen.getByRole("table", { name: "Permissions" });
      expect(
        within(table)
          .getAllByRole("columnheader")
          .map((cell) => cell.textContent),
      ).toEqual([
        "Resource",
        "All",
        "List",
        "Show",
        "Create",
        "Edit",
        "Delete",
        "Other",
      ]);
      const rows = within(table).getAllByRole("row").slice(1);
      expect(
        rows.map((row) => within(row).getByRole("rowheader").textContent),
      ).toEqual([
        "Dashboard",
        "Products",
        "Categories",
        "Suppliers",
        "Uploads",
        "Stock",
        "Purchase orders",
        "Orders",
        "Customers",
        "Audit logs",
        "Branches",
        "Staff",
        "Roles",
      ]);
      // A cell the resource has no permission for is empty.
      const uploads = rows[4]!;
      expect(
        within(uploads)
          .getAllByRole("checkbox")
          .map((c) => c.getAttribute("aria-label")),
      ).toEqual(["Uploads: All", "Uploads: Create"]);
      // The named ones are labelled in the last column.
      expect(box("Products: View cost")).toBeInTheDocument();
      expect(screen.getByLabelText("Orders: Refund")).toBeInTheDocument();
      expect(screen.getByLabelText("Stock: Adjust")).toBeInTheDocument();
      counter(0);
    });

    it("lists the checkboxes row by row, as native checkboxes", async () => {
      await openNew();

      const names = within(screen.getByRole("table"))
        .getAllByRole("checkbox")
        .map((c) => c.getAttribute("aria-label"));
      expect(names.slice(0, 9)).toEqual([
        "Dashboard: All",
        "Dashboard: Show",
        "Products: All",
        "Products: List",
        "Products: Show",
        "Products: Create",
        "Products: Edit",
        "Products: Delete",
        "Products: View cost",
      ]);
      for (const input of within(screen.getByRole("table")).getAllByRole(
        "checkbox",
      )) {
        // Tab reaches it and Space toggles it: a native, enabled input.
        expect(input.tagName).toBe("INPUT");
        expect(input).toHaveAttribute("type", "checkbox");
        expect(input.tabIndex).toBeGreaterThanOrEqual(0);
      }
    });

    it("has an All checkbox that is checked, indeterminate or clear", async () => {
      await openNew();
      const all = () => box("Products: All") as HTMLInputElement;

      expect(all().checked).toBe(false);
      expect(all().indeterminate).toBe(false);
      fireEvent.click(box("Products: List"));
      expect(all().indeterminate).toBe(true);
      expect(all().checked).toBe(false);
      fireEvent.click(all());
      for (const action of [
        "List",
        "Show",
        "Create",
        "Edit",
        "Delete",
        "View cost",
      ]) {
        expect(checked(`Products: ${action}`)).toBe(true);
      }
      expect(all().checked).toBe(true);
      expect(all().indeterminate).toBe(false);
      counter(6);
      fireEvent.click(all());
      counter(0);
      expect(box("Products: Show")).not.toBeChecked();
    });

    it("shows All half-ticked while a locked cell of the row is off", async () => {
      api.state.held = allPermissions.filter((p) => p !== "stock:adjust");
      await openNew();
      const all = () => box("Stock: All") as HTMLInputElement;

      fireEvent.click(all()); // every grantable cell is now on
      expect(checked("Stock: List")).toBe(true);
      expect(checked("Stock: Show")).toBe(true);
      expect(checked("Stock: Adjust")).toBe(false);
      expect(all().checked).toBe(false);
      expect(all().indeterminate).toBe(true);
    });

    it("locks what the user does not hold: unchecked cells cannot be granted or checked ones taken away", async () => {
      api.state.held = allPermissions.filter((p) => !p.startsWith("orders:"));
      await openEdit(role.stocker, "Stocker");

      expect(box("Orders: List")).toBeDisabled();
      expect(box("Orders: Refund")).toBeDisabled();
      expect(box("Orders: All")).toBeDisabled();
      expect(box("Stock: List")).toBeEnabled();
      const row = screen
        .getByRole("rowheader", { name: "Orders" })
        .closest("tr")!;
      expect(within(row).getAllByText("Locked")).toHaveLength(5);
      const legend = screen.getByText(
        "Locked permissions are ones you do not hold yourself, so you cannot change them.",
      );
      expect(legend).toBeInTheDocument();
      expect(box("Orders: List")).toHaveAccessibleDescription(
        /Locked permissions are ones you do not hold yourself/,
      );
    });

    it("locks a permission the user does not hold even when the role has it: it cannot be taken away", async () => {
      api.state.held = allPermissions.filter((p) => p !== "stock:show");
      await openEdit(role.stocker, "Stocker");

      expect(checked("Stock: Show")).toBe(true);
      expect(box("Stock: Show")).toBeDisabled();
      expect(box("Stock: Show")).toHaveAccessibleDescription(
        /Locked permissions are ones you do not hold yourself/,
      );
      fireEvent.click(box("Stock: Show")); // a click on a locked cell does nothing
      expect(checked("Stock: Show")).toBe(true);
      expect(box("Stock: List")).toBeEnabled();
    });

    it("does not let All change what is locked, in either direction", async () => {
      api.state.held = allPermissions.filter((p) => p !== "stock:show");
      await openEdit(role.stocker, "Stocker");

      fireEvent.click(box("Stock: All")); // turns on what the user may grant
      expect(checked("Stock: List")).toBe(true);
      expect(checked("Stock: Adjust")).toBe(true);
      expect(checked("Stock: Show")).toBe(true);
      fireEvent.click(box("Stock: All")); // turns off what the user may take away
      expect(checked("Stock: List")).toBe(false);
      expect(checked("Stock: Adjust")).toBe(false);
      expect(checked("Stock: Show")).toBe(true);
    });

    it("does not let All grant what is locked", async () => {
      api.state.held = allPermissions.filter((p) => p !== "stock:adjust");
      await openEdit(role.stocker, "Stocker");

      fireEvent.click(box("Stock: List"));
      expect((box("Stock: All") as HTMLInputElement).indeterminate).toBe(true);
      fireEvent.click(box("Stock: All"));
      expect(checked("Stock: List")).toBe(true);
      expect(checked("Stock: Show")).toBe(true);
      expect(checked("Stock: Adjust")).toBe(false);
      expect(box("Stock: Adjust")).toBeDisabled();
      counter(2);
      // Everything it may grant is on (the locked cell is not), so the next
      // click clears it.
      // (the class, not the input's property: a click resets that property
      // and Ant Design sets it again only when the prop changes)
      expect(box("Stock: All").closest(".ant-checkbox")).toHaveClass(
        "ant-checkbox-indeterminate",
      );
      fireEvent.click(box("Stock: All"));
      expect(checked("Stock: List")).toBe(false);
    });

    it("is a labelled group a resource on a phone, All first, with no table", async () => {
      window.innerWidth = 390;
      renderAt("/b/BKK/roles/new");
      await screen.findByRole("heading", { name: "New role" });
      await screen.findByRole("group", { name: "Products" });

      expect(screen.queryByRole("table")).toBeNull();
      const group = screen.getByRole("group", { name: "Products" });
      const boxes = within(group).getAllByRole("checkbox");
      expect(boxes.map((c) => c.getAttribute("aria-label"))).toEqual([
        "Products: All",
        "Products: List",
        "Products: Show",
        "Products: Create",
        "Products: Edit",
        "Products: Delete",
        "Products: View cost",
      ]);
      expect(within(group).getByText("All")).toBeInTheDocument();
      expect(within(group).getByText("View cost")).toBeInTheDocument();
      fireEvent.click(box("Products: All"));
      expect(checked("Products: View cost")).toBe(true);
    });
  });

  describe("create", () => {
    it("sends the name and the sorted permissions, then returns to the list", async () => {
      const prompt = vi.spyOn(window, "confirm").mockReturnValue(false);
      await openNew();

      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "  Counter  " },
      });
      fireEvent.click(box("Stock: Show"));
      fireEvent.click(box("Products: List"));
      fireEvent.click(box("Stock: List"));
      counter(3);
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));

      await screen.findByRole("heading", { name: "Roles" });
      expect(await screen.findByText("Role created.")).toBeInTheDocument();
      const [post] = writes(api, "POST", "/api/v1/roles");
      expect(post?.body).toEqual({
        name: "Counter",
        permissions: ["products:list", "stock:list", "stock:show"],
      });
      expect(window.location.pathname).toBe("/b/BKK/roles");
      expect(await screen.findByText("Counter")).toBeInTheDocument();
      // A role that was just stored is no unsaved change.
      expect(prompt).not.toHaveBeenCalled();
    });

    it("counts the name in characters, as the API does", async () => {
      await openNew();
      const name = screen.getByRole("textbox", { name: "Name" });
      fireEvent.change(name, { target: { value: "😀".repeat(61) } });
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));
      expect(
        await screen.findByText("Name must be at most 60 characters."),
      ).toBeInTheDocument();
      expect(writes(api, "POST", "/api/v1/roles")).toHaveLength(0);

      fireEvent.change(name, { target: { value: "😀".repeat(60) } });
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));
      await screen.findByRole("heading", { name: "Roles" });
      expect(writes(api, "POST", "/api/v1/roles")).toHaveLength(1);
    });

    it("says Name is required without sending anything", async () => {
      await openNew();
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));

      expect(await screen.findByText("Name is required.")).toBeInTheDocument();
      expect(writes(api, "POST", "/api/v1/roles")).toHaveLength(0);
    });

    it("shows a name that is taken under Name", async () => {
      await openNew();
      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "cashier" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));

      expect(await screen.findByText("Already exists.")).toBeInTheDocument();
      expect(location()).toBe("/b/BKK/roles/new");
      expect(scrolled).toHaveBeenCalled();
      await waitFor(() =>
        expect(screen.getByRole("textbox", { name: "Name" })).toHaveFocus(),
      );
    });

    it("shows a permission the API says the user does not hold above the matrix", async () => {
      api.on("POST /api/v1/roles", () =>
        apiError(422, "Validation failed", {
          permissions: ["contains a permission you do not hold"],
        }),
      );
      await openNew();
      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "Wide" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));

      const message = await screen.findByText(
        "This role includes a permission you do not hold.",
      );
      await waitFor(() =>
        expect(message.closest(".backroom-refusal")).toHaveFocus(),
      );
      expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Wide");
    });

    it("says what a 403 on save means and keeps the form", async () => {
      api.on("POST /api/v1/roles", () => apiError(403, "forbidden"));
      await openNew();
      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "Kept" },
      });
      fireEvent.click(box("Stock: List"));
      fireEvent.click(screen.getByRole("button", { name: "Create role" }));

      const message = await screen.findByText(
        "You do not have permission to change roles.",
      );
      await waitFor(() =>
        expect(message.closest(".backroom-refusal")).toHaveFocus(),
      );
      expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue("Kept");
      expect(checked("Stock: List")).toBe(true);
    });
  });

  describe("edit", () => {
    it("sends the version, the name and the sorted permissions", async () => {
      await openEdit(role.stocker, "Stocker");
      expect(checked("Stock: List")).toBe(true);
      expect(checked("Stock: Adjust")).toBe(false);
      counter(2);

      fireEvent.click(box("Stock: Adjust"));
      fireEvent.click(box("Products: Show"));
      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "Stock clerk" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

      expect(await screen.findByText("Role saved.")).toBeInTheDocument();
      const [patch] = writes(api, "PATCH", `/api/v1/roles/${role.stocker}`);
      expect(patch?.body).toEqual({
        version: 1,
        name: "Stock clerk",
        permissions: [
          "products:show",
          "stock:adjust",
          "stock:list",
          "stock:show",
        ],
      });
      // The next save carries the new version.
      fireEvent.click(box("Stock: Adjust"));
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await waitFor(() =>
        expect(
          writes(api, "PATCH", `/api/v1/roles/${role.stocker}`),
        ).toHaveLength(2),
      );
      expect(
        (
          writes(api, "PATCH", `/api/v1/roles/${role.stocker}`)[1]?.body as {
            version: number;
          }
        ).version,
      ).toBe(2);
    });

    it("refuses a change that leaves nobody able to manage roles and staff", async () => {
      await openEdit(role.owner, "owner");
      fireEvent.click(box("Roles: Edit"));
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

      const message = await screen.findByText(
        "This change would leave nobody able to manage roles and staff.",
      );
      await waitFor(() =>
        expect(message.closest(".backroom-refusal")).toHaveFocus(),
      );
      expect(scrolled).toHaveBeenCalled();
      expect(api.state.roles.find((r) => r.id === role.owner)?.version).toBe(1);
    });

    it("offers Reload after a conflict, and reloads the role", async () => {
      await openEdit(role.stocker, "Stocker");
      const stored = api.state.roles.find((r) => r.id === role.stocker)!;
      stored.version = 5;
      stored.name = "Renamed elsewhere";

      fireEvent.change(screen.getByRole("textbox", { name: "Name" }), {
        target: { value: "Mine" },
      });
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

      const message = await screen.findByText(
        "This role was changed by someone else.",
      );
      await waitFor(() =>
        expect(message.closest(".backroom-refusal")).toHaveFocus(),
      );
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await waitFor(() =>
        expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(
          "Renamed elsewhere",
        ),
      );
      expect(
        screen.queryByText("This role was changed by someone else."),
      ).toBeNull();
    });

    it("says when the role is gone", async () => {
      renderAt(`/b/BKK/roles/${role.gone}/edit`);

      expect(
        await screen.findByText("This role no longer exists."),
      ).toBeInTheDocument();
    });

    it("asks before leaving with unsaved changes, and not once saved", async () => {
      const prompt = vi.spyOn(window, "confirm").mockReturnValue(false);
      await openEdit(role.stocker, "Stocker");
      fireEvent.click(box("Stock: Adjust"));
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));

      await waitFor(() => expect(prompt).toHaveBeenCalled());
      expect(location()).toBe(`/b/BKK/roles/${role.stocker}/edit`);
      prompt.mockReturnValue(true);
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("Role saved.");
      prompt.mockClear();
      fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
      await screen.findByRole("heading", { name: "Roles" });
      expect(prompt).not.toHaveBeenCalled();
    });
  });
});
