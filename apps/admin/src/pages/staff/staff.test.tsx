import {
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
  branch,
  installFakeApi,
  invitation,
  person,
  role,
} from "../../test/fake-api";

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

const location = () => window.location.pathname + window.location.search;

// A request the page made, by method and path, with its parsed body.
const sent = (api: Api, method: string, path: string) =>
  api.calls.filter((c) => c.method === method && c.path === path);

const listCalls = (api: Api, resource: string) =>
  api.calls
    .filter(
      (c) => c.method === "GET" && c.path.startsWith(`/api/v1/${resource}?`),
    )
    .map((c) => new URL(c.path, "http://x.test").searchParams);

async function choose(label: string, title: string) {
  fireEvent.mouseDown(screen.getByRole("combobox", { name: label }));
  fireEvent.click(
    await waitFor(() => {
      const option = [
        ...document.querySelectorAll(".ant-select-item-option"),
      ].find((o) => o.getAttribute("title") === title);
      expect(option).toBeDefined();
      return option!;
    }),
  );
}

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

// The first table of the page is the staff; the invitations follow it.
const staffTable = () => within(screen.getAllByRole("table")[0]!);

// jsdom never finishes a CSS animation, and Ant Design waits for the end of one
// before it hides a dialog and before it says a dialog has opened (where it
// moves focus). This ends every one that is running.
function endMotion() {
  for (const el of document.querySelectorAll(
    '[class*="-leave-active"], [class*="-enter-active"], [class*="-appear-active"]',
  )) {
    fireEvent.animationEnd(el);
    fireEvent.transitionEnd(el);
  }
}

async function closed(title: string) {
  await waitFor(() => {
    endMotion();
    expect(
      screen
        .queryAllByRole("dialog")
        .find((d) => within(d).queryByText(title) !== null),
    ).toBeUndefined();
  });
}

async function openList() {
  renderAt("/b/BKK/staff");
  await screen.findByRole("heading", { name: "Staff", level: 2 });
  await screen.findByText("Mali Manager");
}

async function openEdit(id: string, name: string) {
  renderAt(`/b/BKK/staff/${id}/edit`);
  await screen.findByRole("heading", { name });
  await waitFor(() =>
    expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(name),
  );
}

// The open dialog with this title (antd gives every dialog one id in tests).
async function dialog(title: string) {
  const found = await waitFor(() => {
    endMotion();
    const one = screen
      .queryAllByRole("dialog")
      .find((d) => within(d).queryByText(title) !== null);
    expect(one).toBeDefined();
    return one!;
  });
  return within(found);
}

describe("staff", () => {
  let api: Api;

  beforeEach(() => {
    Element.prototype.scrollIntoView =
      vi.fn() as unknown as typeof Element.prototype.scrollIntoView;
    resetSession();
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("list", () => {
    it("shows the people with their branches and roles, and Staff before Roles in the sider", async () => {
      await openList();
      expect(
        screen
          .getAllByRole("columnheader")
          .slice(0, 6)
          .map((c) => c.textContent),
      ).toEqual(["Name", "Email", "Branches", "Status", "Updated", "Actions"]);
      const owner = staffTable().getByText("Owner Example").closest("tr")!;
      expect(within(owner).getByText("BKK · owner")).toBeInTheDocument();
      expect(within(owner).getByText("CNX · owner")).toBeInTheDocument();
      expect(within(owner).getByText("Active")).toBeInTheDocument();
      const former = staffTable().getByText("Former Staff").closest("tr")!;
      expect(within(former).getByText("Inactive")).toBeInTheDocument();
      const items = screen.getAllByRole("menuitem").map((i) => i.textContent);
      expect(items.indexOf("Staff")).toBeGreaterThan(-1);
      expect(items.indexOf("Staff")).toBe(items.indexOf("Roles") - 1);
    });

    it("lists the invitations in a second section with their status", async () => {
      await openList();
      await screen.findByText("new.hire@backroom.test");
      const section = within(
        screen
          .getByRole("heading", { name: "Invitations" })
          .closest("section")!,
      );
      expect(
        section.getAllByRole("columnheader").map((c) => c.textContent),
      ).toEqual([
        "Email",
        "Name",
        "Branch",
        "Role",
        "Status",
        "Expires",
        "Actions",
      ]);
      const rowOf = (email: string) => section.getByText(email).closest("tr")!;
      expect(
        within(rowOf("new.hire@backroom.test")).getByText("Pending"),
      ).toBeInTheDocument();
      expect(
        within(rowOf("late@backroom.test")).getByText("Expired"),
      ).toBeInTheDocument();
      expect(
        within(rowOf("joined@backroom.test")).getByText("Accepted"),
      ).toBeInTheDocument();
      expect(
        within(rowOf("withdrawn@backroom.test")).getByText("Revoked"),
      ).toBeInTheDocument();
      // Resend and Revoke on the open ones only.
      expect(
        section.getAllByRole("button", { name: /^Resend invitation for / }),
      ).toHaveLength(3);
      expect(
        within(rowOf("joined@backroom.test")).queryByRole("button", {
          name: /Resend/,
        }),
      ).toBeNull();
      expect(
        within(rowOf("withdrawn@backroom.test")).queryByRole("button", {
          name: /Revoke/,
        }),
      ).toBeNull();
    });

    it("says so when there are no invitations", async () => {
      api.state.invitations = [];
      await openList();
      await screen.findByText("No invitations yet.");
    });

    it("hides Invite staff, Edit, Resend and Revoke from someone without staff:create and staff:edit", async () => {
      api.state.held = allPermissions.filter(
        (p) => p !== "staff:create" && p !== "staff:edit",
      );
      await openList();
      await screen.findByText("new.hire@backroom.test");
      expect(screen.queryByRole("button", { name: "Invite staff" })).toBeNull();
      expect(screen.queryByRole("button", { name: /^Edit / })).toBeNull();
      expect(screen.queryByRole("button", { name: /^Resend/ })).toBeNull();
      expect(screen.queryByRole("button", { name: /^Revoke/ })).toBeNull();
      expect(
        screen.queryByRole("columnheader", { name: "Actions" }),
      ).toBeNull();
    });

    it("searches by name or email and filters by status", async () => {
      await openList();
      type(
        screen.getByRole("textbox", { name: "Search by name or email" }),
        "mali",
      );
      await waitFor(() =>
        expect(staffTable().queryByText("Owner Example")).toBeNull(),
      );
      expect(screen.getByText("Mali Manager")).toBeInTheDocument();
      const filters = JSON.parse(
        listCalls(api, "staff").at(-1)!.get("filters")!,
      );
      expect(filters).toEqual([
        {
          operator: "or",
          value: [
            { field: "name", operator: "contains", value: "mali" },
            { field: "email", operator: "contains", value: "mali" },
          ],
        },
      ]);

      type(
        screen.getByRole("textbox", { name: "Search by name or email" }),
        "",
      );
      await screen.findByText("Owner Example");
      await choose("Status", "Inactive");
      await waitFor(() =>
        expect(staffTable().queryByText("Owner Example")).toBeNull(),
      );
      await staffTable().findByText("Former Staff");
      expect(
        JSON.parse(listCalls(api, "staff").at(-1)!.get("filters")!),
      ).toEqual([{ field: "is_active", operator: "eq", value: false }]);
    });

    it("keeps the rows that loaded and says so when a reload fails", async () => {
      await openList();
      api.on("GET /api/v1/staff", () => apiError(500, "internal server error"));
      type(
        screen.getByRole("textbox", { name: "Search by name or email" }),
        "o",
      );
      await screen.findByText("Could not load staff.");
      expect(staffTable().getByText("Owner Example")).toBeInTheDocument();
      api.off("GET /api/v1/staff");
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() =>
        expect(screen.queryByText("Could not load staff.")).toBeNull(),
      );
    });

    it("opens the edit page of a person", async () => {
      await openList();
      fireEvent.click(
        screen.getByRole("button", { name: "Edit Mali Manager" }),
      );
      await screen.findByRole("heading", { name: "Mali Manager", level: 2 });
      expect(location()).toBe(`/b/BKK/staff/${person.manager}/edit`);
    });

    it("shows cards on a phone", async () => {
      window.innerWidth = 390;
      await openList();
      expect(screen.queryByRole("table")).toBeNull();
      const card = screen.getByText("Mali Manager").closest(".ant-card")!;
      expect(
        within(card as HTMLElement).getByText("BKK · manager"),
      ).toBeInTheDocument();
      expect(
        within(card as HTMLElement).getByRole("button", {
          name: "Edit Mali Manager",
        }),
      ).toBeVisible();
    });
  });

  describe("pending invitations on a phone", () => {
    it("says how many are waiting above the cards, and takes the user to the section", async () => {
      window.innerWidth = 390;
      await openList();
      // The pending one and the one that grants more than the user holds.
      const line = await screen.findByRole("button", {
        name: "2 pending invitations",
      });
      expect(
        line.compareDocumentPosition(screen.getByText("Mali Manager")) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
      fireEvent.click(line);
      expect(
        screen.getByRole("heading", { name: "Invitations" }),
      ).toHaveFocus();
    });

    it("says nothing when none is pending, and has no line on a desktop", async () => {
      window.innerWidth = 390;
      for (const row of api.state.invitations) {
        row.status = "revoked";
      }
      await openList();
      await screen.findByText("Mali Manager");
      expect(
        screen.queryByRole("button", { name: /pending invitation/ }),
      ).toBeNull();
    });

    it("is not on a desktop", async () => {
      await openList();
      expect(
        screen.queryByRole("button", { name: /pending invitation/ }),
      ).toBeNull();
    });
  });

  describe("invite", () => {
    async function openModal() {
      await openList();
      fireEvent.click(screen.getByRole("button", { name: "Invite staff" }));
      return dialog("Invite staff");
    }

    async function fill(
      modal: Awaited<ReturnType<typeof openModal>>,
      email = "fresh@backroom.test",
    ) {
      type(modal.getByRole("textbox", { name: "Email" }), email);
      type(modal.getByRole("textbox", { name: "Name" }), "Fresh Face");
      await choose("Role", "cashier");
    }

    it("sends the invitation, closes, says so and reloads the list", async () => {
      const modal = await openModal();
      expect(modal.getByRole("button", { name: "Cancel" })).toBeInTheDocument();
      await fill(modal);
      const before = listCalls(api, "invitations").length;
      fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
      await screen.findByText("Invitation sent to fresh@backroom.test.");
      expect(sent(api, "POST", "/api/v1/invitations")[0]!.body).toEqual({
        email: "fresh@backroom.test",
        name: "Fresh Face",
        branch_id: branch.bkk,
        role_id: role.cashier,
      });
      await closed("Invite staff");
      await waitFor(() =>
        expect(listCalls(api, "invitations").length).toBeGreaterThan(before),
      );
      await screen.findByText("fresh@backroom.test");
    });

    it("offers the user's own branches and every role", async () => {
      const modal = await openModal();
      fireEvent.mouseDown(modal.getByRole("combobox", { name: "Branch" }));
      await waitFor(() =>
        expect(
          document.querySelectorAll(".ant-select-item-option").length,
        ).toBeGreaterThan(0),
      );
      const titles = [
        ...document.querySelectorAll(".ant-select-item-option"),
      ].map((o) => o.getAttribute("title"));
      expect(titles).toEqual(["BKK — Bangkok", "CNX — Chiang Mai"]);
      expect(
        modal.getByRole("button", { name: "Send invitation" }),
      ).toBeInTheDocument();
    });

    const refusals: [string, (api: Api) => void, string, string?][] = [
      [
        "an address that is on the team",
        () => undefined,
        "Someone with this email is already on the team.",
        "owner@backroom.test",
      ],
      [
        "an address with an open invitation",
        () => undefined,
        "This email already has an open invitation.",
        "new.hire@backroom.test",
      ],
      [
        "a role that grants too much",
        (a) => {
          a.state.held = allPermissions.filter((p) => p !== "roles:delete");
        },
        "This role grants a permission you do not hold.",
        "fresh@backroom.test",
      ],
    ];
    for (const [name, setup, sentenceText, email] of refusals) {
      it(`says under the field: ${name}`, async () => {
        setup(api);
        const modal = await openModal();
        type(
          modal.getByRole("textbox", { name: "Email" }),
          email ?? "fresh@backroom.test",
        );
        type(modal.getByRole("textbox", { name: "Name" }), "Fresh Face");
        await choose(
          "Role",
          name === "a role that grants too much" ? "owner" : "cashier",
        );
        fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
        await modal.findByText(sentenceText);
        // The dialog stays, with what was typed.
        expect(modal.getByRole("textbox", { name: "Name" })).toHaveValue(
          "Fresh Face",
        );
        expect(screen.queryByText(/Invitation sent to/)).toBeNull();
      });
    }

    it("says it inline when the user may not invite to the branch", async () => {
      api.state.noStaffEdit.add(branch.bkk);
      const modal = await openModal();
      await fill(modal);
      fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
      await modal.findByText("You cannot invite staff to this branch.");
    });

    it("says it inline when the invitations are throttled", async () => {
      api.state.invitationLimit = 0;
      const modal = await openModal();
      await fill(modal);
      fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
      await modal.findByText("Too many requests. Try again in 30 minutes.");
    });

    it("clears an old refusal on the next attempt", async () => {
      const modal = await openModal();
      await fill(modal, "owner@backroom.test");
      fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
      await modal.findByText("Someone with this email is already on the team.");
      type(
        modal.getByRole("textbox", { name: "Email" }),
        "other@backroom.test",
      );
      fireEvent.click(modal.getByRole("button", { name: "Send invitation" }));
      await screen.findByText("Invitation sent to other@backroom.test.");
      expect(
        screen.queryByText("Someone with this email is already on the team."),
      ).toBeNull();
    });
  });

  describe("resend and revoke", () => {
    it("sends again and says so", async () => {
      await openList();
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Resend invitation for late@backroom.test",
        }),
      );
      await screen.findByText("Invitation sent again to late@backroom.test.");
      expect(
        sent(api, "POST", `/api/v1/invitations/${invitation.expired}/resend`),
      ).toHaveLength(1);
      // The expired one is pending again.
      await waitFor(() =>
        expect(
          within(
            screen.getByText("late@backroom.test").closest("tr")!,
          ).getByText("Pending"),
        ).toBeInTheDocument(),
      );
    });

    it("asks before revoking, with Cancel focused, and revokes on Revoke", async () => {
      await openList();
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Revoke invitation for new.hire@backroom.test",
        }),
      );
      const ask = await dialog(
        "Revoke the invitation for new.hire@backroom.test?",
      );
      expect(
        ask.getByText("The link in their email stops working."),
      ).toBeInTheDocument();
      await waitFor(() => {
        endMotion();
        expect(ask.getByRole("button", { name: "Cancel" })).toHaveFocus();
      });
      fireEvent.click(ask.getByRole("button", { name: "Cancel" }));
      await closed("Revoke the invitation for new.hire@backroom.test?");
      expect(
        sent(api, "DELETE", `/api/v1/invitations/${invitation.pending}`),
      ).toHaveLength(0);

      fireEvent.click(
        screen.getByRole("button", {
          name: "Revoke invitation for new.hire@backroom.test",
        }),
      );
      const again = await dialog(
        "Revoke the invitation for new.hire@backroom.test?",
      );
      fireEvent.click(again.getByRole("button", { name: "Revoke" }));
      await screen.findByText("Invitation for new.hire@backroom.test revoked.");
      expect(
        sent(api, "DELETE", `/api/v1/invitations/${invitation.pending}`),
      ).toHaveLength(1);
      await waitFor(() =>
        expect(
          within(
            screen.getByText("new.hire@backroom.test").closest("tr")!,
          ).getByText("Revoked"),
        ).toBeInTheDocument(),
      );
    });

    it("says why an invitation that grants more than the user holds cannot be changed", async () => {
      await openList();
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Resend invitation for big@backroom.test",
        }),
      );
      await screen.findByText(
        "This invitation grants a permission you do not hold, so you cannot change it.",
      );
    });
  });

  describe("a refused resend or revoke", () => {
    const refusals: [
      number,
      string,
      Record<string, string[]> | undefined,
      string,
    ][] = [
      [
        403,
        "forbidden",
        undefined,
        "You cannot manage invitations for this branch.",
      ],
      [
        409,
        "invitation is no longer open",
        undefined,
        "This invitation is no longer open.",
      ],
      [
        422,
        "Validation failed",
        { id: ["holds a permission you do not hold"] },
        "This invitation grants a permission you do not hold, so you cannot change it.",
      ],
      [
        429,
        "too many attempts",
        undefined,
        "Too many requests. Try again in 30 minutes.",
      ],
    ];
    for (const [status, message, errors, text] of refusals) {
      for (const action of ["Resend", "Revoke"]) {
        it(`shows ${status} inline under the row of ${action}`, async () => {
          await openList();
          const path = `/api/v1/invitations/${invitation.pending}`;
          if (action === "Resend") {
            api.on(`POST ${path}/resend`, () =>
              apiError(
                status,
                message,
                errors,
                status === 429 ? { "Retry-After": "1800" } : undefined,
              ),
            );
          } else {
            api.on(`DELETE ${path}`, () =>
              apiError(
                status,
                message,
                errors,
                status === 429 ? { "Retry-After": "1800" } : undefined,
              ),
            );
          }
          fireEvent.click(
            await screen.findByRole("button", {
              name: `${action} invitation for new.hire@backroom.test`,
            }),
          );
          if (action === "Revoke") {
            fireEvent.click(
              (
                await dialog(
                  "Revoke the invitation for new.hire@backroom.test?",
                )
              ).getByRole("button", { name: "Revoke" }),
            );
          }
          const row = screen.getByText("new.hire@backroom.test").closest("tr")!;
          await within(row).findByText(text);
          expect(within(row).getByRole("alert")).toHaveTextContent(text);
        });
      }
    }

    it("shows it under the card on a phone, and clears it on the next attempt", async () => {
      window.innerWidth = 390;
      await openList();
      api.on(`POST /api/v1/invitations/${invitation.pending}/resend`, () =>
        apiError(403, "forbidden"),
      );
      fireEvent.click(
        await screen.findByRole("button", {
          name: "Resend invitation for new.hire@backroom.test",
        }),
      );
      const card = screen.getByText("new.hire@backroom.test").closest("li")!;
      await within(card).findByText(
        "You cannot manage invitations for this branch.",
      );
      api.off(`POST /api/v1/invitations/${invitation.pending}/resend`);
      fireEvent.click(
        within(card).getByRole("button", {
          name: "Resend invitation for new.hire@backroom.test",
        }),
      );
      await waitFor(() => expect(within(card).queryByRole("alert")).toBeNull());
    });

    it("shows a dash for a closed invitation whose role is gone", async () => {
      const closed = api.state.invitations.find(
        (i) => i.id === invitation.revoked,
      )!;
      (closed as { role: unknown }).role = null;
      await openList();
      const row = (await screen.findByText("withdrawn@backroom.test")).closest(
        "tr",
      )!;
      expect(within(row).getByText("—")).toBeInTheDocument();
    });
  });

  describe("edit", () => {
    it("is a form: the name as the heading with the email under it, the email as text, a labelled switch with its state", async () => {
      await openEdit(person.manager, "Mali Manager");
      // The person's name is the heading, the email is the line under it.
      expect(
        screen.getByRole("heading", { name: "Mali Manager", level: 2 }),
      ).toBeInTheDocument();
      // The email is text with a hint, not an input.
      expect(screen.queryByRole("textbox", { name: "Email" })).toBeNull();
      expect(screen.getAllByText("mali@backroom.test")).toHaveLength(2);
      expect(screen.getByText("Email cannot be changed.")).toBeInTheDocument();
      expect(screen.getByRole("switch", { name: "Active" })).toBeChecked();
      expect(screen.getByText("Can sign in.")).toBeInTheDocument();
      const row = await screen.findByRole("listitem", { name: "BKK Bangkok" });
      expect(
        within(row).getByRole("combobox", { name: "Role in Bangkok" }),
      ).toBeInTheDocument();
      expect(
        within(row).getByRole("button", { name: "Remove from Bangkok" }),
      ).toBeInTheDocument();
    });

    it("renames with the version and says so", async () => {
      await openEdit(person.manager, "Mali Manager");
      type(screen.getByRole("textbox", { name: "Name" }), "Mali Renamed");
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("Changes saved.");
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.manager}`)[0]!.body,
      ).toEqual({
        version: 1,
        name: "Mali Renamed",
      });
      // The next save carries the new version.
      type(screen.getByRole("textbox", { name: "Name" }), "Mali Again");
      fireEvent.click(
        await screen.findByRole("button", { name: /Save changes/ }),
      );
      await waitFor(() =>
        expect(
          sent(api, "PATCH", `/api/v1/staff/${person.manager}`),
        ).toHaveLength(2),
      );
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.manager}`)[1]!.body,
      ).toEqual({ version: 2, name: "Mali Again" });
    });

    it("refuses an empty name without asking the server", async () => {
      await openEdit(person.manager, "Mali Manager");
      type(screen.getByRole("textbox", { name: "Name" }), "   ");
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("Name is required.");
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.manager}`),
      ).toHaveLength(0);
    });

    it("offers a reload when somebody else changed the person", async () => {
      await openEdit(person.manager, "Mali Manager");
      api.state.staff.find((s) => s.id === person.manager)!.version = 5;
      type(screen.getByRole("textbox", { name: "Name" }), "Mali Renamed");
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("This person was changed by someone else.");
      expect(screen.getByRole("textbox", { name: "Name" })).toBeDisabled();
      fireEvent.click(screen.getByRole("button", { name: "Reload" }));
      await waitFor(() =>
        expect(screen.getByRole("textbox", { name: "Name" })).toHaveValue(
          "Mali Manager",
        ),
      );
      expect(
        screen.queryByText("This person was changed by someone else."),
      ).toBeNull();
    });

    it("asks before deactivating, with Cancel focused, then deactivates", async () => {
      await openEdit(person.manager, "Mali Manager");
      fireEvent.click(screen.getByRole("switch", { name: "Active" }));
      const ask = await dialog("Deactivate Mali Manager?");
      expect(
        ask.getByText(
          "They are signed out at once and cannot sign in until reactivated.",
        ),
      ).toBeInTheDocument();
      await waitFor(() => {
        endMotion();
        expect(ask.getByRole("button", { name: "Cancel" })).toHaveFocus();
      });
      fireEvent.click(ask.getByRole("button", { name: "Cancel" }));
      await closed("Deactivate Mali Manager?");
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.manager}`),
      ).toHaveLength(0);
      expect(screen.getByRole("switch", { name: "Active" })).toBeChecked();

      fireEvent.click(screen.getByRole("switch", { name: "Active" }));
      const again = await dialog("Deactivate Mali Manager?");
      fireEvent.click(again.getByRole("button", { name: "Deactivate" }));
      await screen.findByText("Mali Manager deactivated.");
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.manager}`)[0]!.body,
      ).toEqual({ version: 1, is_active: false });
      expect(screen.getByRole("switch", { name: "Active" })).not.toBeChecked();
      expect(screen.getByText("Cannot sign in.")).toBeInTheDocument();
    });

    it("reactivates at once, without a question", async () => {
      await openEdit(person.former, "Former Staff");
      expect(screen.getByRole("switch", { name: "Active" })).not.toBeChecked();
      fireEvent.click(screen.getByRole("switch", { name: "Active" }));
      await screen.findByText("Former Staff reactivated.");
      expect(
        sent(api, "PATCH", `/api/v1/staff/${person.former}`)[0]!.body,
      ).toEqual({ version: 1, is_active: true });
      expect(screen.queryByRole("dialog", { name: /Deactivate/ })).toBeNull();
    });

    it("says why a person cannot be changed, next to the switch", async () => {
      await openEdit(person.overlord, "Ola Overlord");
      fireEvent.click(screen.getByRole("switch", { name: "Active" }));
      fireEvent.click(
        (await dialog("Deactivate Ola Overlord?")).getByRole("button", {
          name: "Deactivate",
        }),
      );
      await screen.findByText(
        "Ola Overlord holds a permission you do not hold, so you cannot change this.",
      );
      expect(screen.getByRole("switch", { name: "Active" })).toBeChecked();
    });

    it("says it when deactivating would leave nobody to manage staff", async () => {
      api.state.lockout.add(person.manager);
      await openEdit(person.manager, "Mali Manager");
      fireEvent.click(screen.getByRole("switch", { name: "Active" }));
      fireEvent.click(
        (await dialog("Deactivate Mali Manager?")).getByRole("button", {
          name: "Deactivate",
        }),
      );
      await screen.findByText(
        "This change would leave nobody able to manage roles and staff.",
      );
    });

    it("disables the switch on one's own page, shows each role as text and says why", async () => {
      await openEdit(person.owner, "Owner Example");
      await screen.findByRole("listitem", { name: "BKK Bangkok" });
      expect(screen.getByRole("switch", { name: "Active" })).toBeDisabled();
      expect(screen.getByText("You cannot deactivate yourself.")).toBeVisible();
      // No control, one line under each row.
      expect(screen.queryByRole("combobox", { name: /Role in/ })).toBeNull();
      expect(screen.queryByRole("button", { name: /Remove from/ })).toBeNull();
      for (const name of ["BKK Bangkok", "CNX Chiang Mai"]) {
        const row = screen.getByRole("listitem", { name });
        expect(within(row).getByText("owner")).toBeInTheDocument();
        expect(
          within(row).getByText("You cannot change your own role."),
        ).toBeVisible();
      }
    });

    it("shows a role as text with the reason when the API says it is not editable", async () => {
      // Ola holds more than the user does, in BKK.
      api.state.staff.find((s) => s.id === person.overlord)!.branches = [
        {
          branch: {
            id: branch.bkk,
            code: "BKK",
            name: "Bangkok",
            is_active: true,
          },
          role: { id: role.owner, name: "owner" },
          version: 1,
          editable: true,
          reason: null,
        },
      ];
      await openEdit(person.overlord, "Ola Overlord");
      const row = await screen.findByRole("listitem", { name: "BKK Bangkok" });
      expect(within(row).getByText("owner")).toBeInTheDocument();
      expect(
        within(row).getByText(
          "Ola Overlord holds a permission you do not hold.",
        ),
      ).toBeVisible();
      expect(within(row).queryByRole("combobox")).toBeNull();
      expect(within(row).queryByRole("button")).toBeNull();
    });

    it("shows a role as text when the user cannot manage staff in the branch", async () => {
      api.state.noStaffEdit.add(branch.bkk);
      await openEdit(person.manager, "Mali Manager");
      const row = await screen.findByRole("listitem", { name: "BKK Bangkok" });
      expect(within(row).getByText("manager")).toBeInTheDocument();
      expect(
        within(row).getByText("You cannot manage staff in this branch."),
      ).toBeVisible();
      expect(within(row).queryByRole("combobox")).toBeNull();
      expect(within(row).queryByRole("button")).toBeNull();
    });

    it("closes the Changes saved notification when a conflict is shown", async () => {
      await openEdit(person.manager, "Mali Manager");
      type(screen.getByRole("textbox", { name: "Name" }), "Mali Renamed");
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("Changes saved.");
      // Somebody else changes the person; the next save conflicts.
      api.state.staff.find((s) => s.id === person.manager)!.version += 1;
      type(screen.getByRole("textbox", { name: "Name" }), "Mali Again");
      fireEvent.click(screen.getByRole("button", { name: "Save changes" }));
      await screen.findByText("This person was changed by someone else.");
      await waitFor(() => {
        endMotion();
        expect(screen.queryByText("Changes saved.")).toBeNull();
      });
    });

    it("makes every button of the page at least 40 px tall", async () => {
      await openEdit(person.manager, "Mali Manager");
      await screen.findByRole("listitem", { name: "BKK Bangkok" });
      const buttons = screen
        .getAllByRole("button")
        .filter((b) => !b.closest(".ant-layout-sider, header"));
      const small = buttons.filter(
        (b) =>
          b.closest("main, .ant-layout-content") &&
          !b.classList.contains("backroom-touch") &&
          b.getAttribute("role") !== "switch" &&
          !b.closest(".ant-select"),
      );
      expect(small.map((b) => b.textContent)).toEqual([]);
    });

    it("changes a role with one request", async () => {
      await openEdit(person.manager, "Mali Manager");
      await screen.findByRole("listitem", { name: "BKK Bangkok" });
      await choose("Role in Bangkok", "cashier");
      await screen.findByText("Role updated.");
      expect(
        sent(
          api,
          "PUT",
          `/api/v1/staff/${person.manager}/branches/${branch.bkk}`,
        )[0]!.body,
      ).toEqual({ role_id: role.cashier });
    });

    it("adds to a branch the person is not in", async () => {
      await openEdit(person.manager, "Mali Manager");
      await screen.findByRole("listitem", { name: "BKK Bangkok" });
      await choose("Branch to add", "CNX — Chiang Mai");
      await choose("Role to add", "cashier");
      fireEvent.click(screen.getByRole("button", { name: "Add" }));
      await screen.findByText("Added to Chiang Mai.");
      expect(
        sent(
          api,
          "PUT",
          `/api/v1/staff/${person.manager}/branches/${branch.cnx}`,
        )[0]!.body,
      ).toEqual({ role_id: role.cashier });
      await screen.findByRole("listitem", { name: "CNX Chiang Mai" });
    });

    it("asks before removing, and removes", async () => {
      await openEdit(person.manager, "Mali Manager");
      fireEvent.click(
        await screen.findByRole("button", { name: "Remove from Bangkok" }),
      );
      const ask = await dialog("Remove Mali Manager from Bangkok?");
      fireEvent.click(ask.getByRole("button", { name: "Cancel" }));
      await closed("Remove Mali Manager from Bangkok?");
      expect(
        sent(
          api,
          "DELETE",
          `/api/v1/staff/${person.manager}/branches/${branch.bkk}`,
        ),
      ).toHaveLength(0);
      fireEvent.click(
        screen.getByRole("button", { name: "Remove from Bangkok" }),
      );
      fireEvent.click(
        (await dialog("Remove Mali Manager from Bangkok?")).getByRole(
          "button",
          { name: "Remove" },
        ),
      );
      await screen.findByText("Removed from Bangkok.");
      await waitFor(() =>
        expect(
          screen.queryByRole("listitem", { name: "BKK Bangkok" }),
        ).toBeNull(),
      );
    });

    // What the API refuses after the page was loaded: the page showed the row
    // as editable, then something changed.
    const refusals: [string, () => void, string][] = [
      [
        "holds more",
        () => api.state.holdsMore.add(person.manager),
        "Mali Manager holds a permission you do not hold, so you cannot change this.",
      ],
      [
        "lockout",
        () => api.state.lockout.add(person.manager),
        "This change would leave nobody able to manage roles and staff.",
      ],
      [
        "a role that grants too much",
        () => {
          api.state.held = allPermissions.filter((p) => p !== "roles:delete");
        },
        "This role grants a permission you do not hold.",
      ],
      [
        "no permission in the branch",
        () => api.state.noStaffEdit.add(branch.bkk),
        "You cannot manage staff in this branch.",
      ],
    ];
    for (const [name, change, sentenceText] of refusals) {
      it(`shows the refusal on the row: ${name}`, async () => {
        await openEdit(person.manager, "Mali Manager");
        const row = await screen.findByRole("listitem", {
          name: "BKK Bangkok",
        });
        change();
        await choose(
          "Role in Bangkok",
          name === "a role that grants too much" ? "owner" : "cashier",
        );
        await within(row).findByText(sentenceText);
        expect(within(row).getByRole("alert")).toHaveTextContent(sentenceText);
        // The role shown is still the one the person holds.
        expect(within(row).getByTitle("manager")).toBeInTheDocument();
      });
    }

    it("shows the refusal of a removal on its row", async () => {
      api.state.lockout.add(person.manager);
      await openEdit(person.manager, "Mali Manager");
      fireEvent.click(
        await screen.findByRole("button", { name: "Remove from Bangkok" }),
      );
      fireEvent.click(
        (await dialog("Remove Mali Manager from Bangkok?")).getByRole(
          "button",
          { name: "Remove" },
        ),
      );
      const row = await screen.findByRole("listitem", { name: "BKK Bangkok" });
      await within(row).findByText(
        "This change would leave nobody able to manage roles and staff.",
      );
    });

    it("disables only the row that has a request on its way", async () => {
      await openEdit(person.manager, "Mali Manager");
      await screen.findByRole("listitem", { name: "BKK Bangkok" });
      const release = api.hold(
        `PUT /api/v1/staff/${person.manager}/branches/${branch.bkk}`,
      );
      await choose("Role in Bangkok", "cashier");
      await waitFor(() =>
        expect(
          screen.getByRole("combobox", { name: "Role in Bangkok" }),
        ).toBeDisabled(),
      );
      expect(
        screen.getByRole("button", { name: "Remove from Bangkok" }),
      ).toBeDisabled();
      // Another branch can be added meanwhile.
      expect(
        screen.getByRole("combobox", { name: "Branch to add" }),
      ).toBeEnabled();
      release();
      await screen.findByText("Role updated.");
      expect(
        screen.getByRole("combobox", { name: "Role in Bangkok" }),
      ).toBeEnabled();
    });

    it("says the person no longer exists", async () => {
      renderAt(`/b/BKK/staff/${person.gone}/edit`);
      await screen.findByText("This person no longer exists.");
    });

    it("is not offered without staff:edit", async () => {
      api.state.held = allPermissions.filter((p) => p !== "staff:edit");
      renderAt(`/b/BKK/staff/${person.manager}/edit`);
      await screen.findByText("You do not have permission to see this page.");
    });
  });
});
