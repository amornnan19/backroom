import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import { resetSession } from "../../providers/auth-provider";
import {
  apiError,
  installFakeApi,
  invitation,
  inviteToken,
  user,
} from "../../test/fake-api";

type Api = ReturnType<typeof installFakeApi>;

const invalidText =
  "This invitation link is not valid or has expired. Ask the person who invited you for a new one. If you already created your account, sign in.";
const strong = "a long enough passphrase";

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

const location = () => window.location.pathname + window.location.search;

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

async function openValid(token: string = inviteToken.valid) {
  renderAt(`/accept-invitation?token=${token}`);
  await screen.findByRole("button", { name: "Create account" });
}

const acceptCalls = (api: Api) =>
  api.calls.filter((c) => c.path === "/api/v1/auth/invitations/accept");
const lookupCalls = (api: Api) =>
  api.calls.filter((c) => c.path === "/api/v1/auth/invitations/lookup");

async function submit(password = strong, confirm = password) {
  type(screen.getByLabelText("Password"), password);
  type(screen.getByLabelText("Confirm password"), confirm);
  fireEvent.click(screen.getByRole("button", { name: "Create account" }));
}

describe("accept invitation", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: false });
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    cleanup();
  });

  it("looks the token up in the body and shows who is invited where", async () => {
    await openValid();
    expect(
      screen.getByText("You have been invited to Bangkok as cashier."),
    ).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveValue(
      "new.hire@backroom.test",
    );
    expect(screen.getByLabelText("Email")).toHaveAttribute("readonly");
    expect(screen.getByLabelText("Name")).toHaveValue("Invited pending");
    // The token is in the body, never in the path.
    expect(lookupCalls(api)).toHaveLength(1);
    expect(lookupCalls(api)[0]!.body).toEqual({ token: inviteToken.valid });
    expect(api.calls.some((c) => c.path.includes(inviteToken.valid))).toBe(
      false,
    );
  });

  it("removes the token from the address once it has been read", async () => {
    await openValid();
    expect(window.location.href).not.toContain(inviteToken.valid);
    expect(location()).toBe("/accept-invitation");
    // The form still works from the token in memory.
    await submit();
    await screen.findByRole("heading", { name: "Sign in" });
    expect(acceptCalls(api)[0]!.body).toMatchObject({
      token: inviteToken.valid,
    });
  });

  it("creates the account and sends the user to the sign-in page with a notice, without the token", async () => {
    await openValid();
    type(screen.getByLabelText("Name"), "  Real Name ");
    await submit();
    await screen.findByRole("heading", { name: "Sign in" });
    expect(screen.getByRole("status")).toHaveTextContent(
      "Your account is ready. Sign in.",
    );
    expect(acceptCalls(api)[0]!.body).toEqual({
      token: inviteToken.valid,
      password: strong,
      name: "Real Name",
    });
    expect(location()).toBe("/login?reason=invited");
    expect(location()).not.toContain(inviteToken.valid);
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
  });

  it("does not send the form when the passwords differ", async () => {
    await openValid();
    await submit(strong, "something else entirely");
    await screen.findByText("Passwords do not match.");
    expect(acceptCalls(api)).toHaveLength(0);
  });

  it("shows the weak-password message on the field and keeps the form", async () => {
    await openValid();
    await submit("short");
    await screen.findByText("Must be at least 10 characters.");
    expect(screen.getByLabelText("Password")).toHaveValue("short");
    expect(
      screen.getByRole("button", { name: "Create account" }),
    ).toBeEnabled();
  });

  it("says the link is not valid for an unknown token, with no form", async () => {
    renderAt(
      "/accept-invitation?token=nonenonenonenonenonenonenonenonenonenonenon",
    );
    await screen.findByText(invalidText);
    expect(screen.queryByRole("button", { name: "Create account" })).toBeNull();
    expect(screen.queryByLabelText("Password")).toBeNull();
    expect(
      screen.getByRole("link", { name: "Back to sign in" }),
    ).toHaveAttribute("href", "/login");
  });

  it("says the link is not valid when there is no token", async () => {
    renderAt("/accept-invitation");
    await screen.findByText(invalidText);
    expect(lookupCalls(api)).toHaveLength(0);
  });

  it("says the link is not valid when accepting is answered 404", async () => {
    await openValid();
    api.on("POST /api/v1/auth/invitations/accept", () =>
      apiError(404, "invitation is not valid"),
    );
    await submit();
    await screen.findByText(invalidText);
    expect(screen.queryByRole("button", { name: "Create account" })).toBeNull();
  });

  it("says the link is not valid when accepting is answered 409", async () => {
    // The fake answers 409 for this token once the lookup has passed.
    api.state.tokens[inviteToken.gone] = invitation.pending;
    await openValid(inviteToken.gone);
    await submit();
    await screen.findByText(invalidText);
  });

  it("keeps the form and says so when the server is busy or the user is throttled", async () => {
    await openValid(inviteToken.busy);
    await submit();
    await screen.findByText("The server is busy. Try again in a moment.");
    expect(screen.getByLabelText("Password")).toHaveValue(strong);
    api.on("POST /api/v1/auth/invitations/accept", () =>
      apiError(429, "too many attempts", undefined, { "Retry-After": "900" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Create account" }));
    await screen.findByText("Too many requests. Try again in 15 minutes.");
    expect(screen.getByLabelText("Password")).toHaveValue(strong);
  });

  it("offers a retry when the lookup is throttled", async () => {
    api.on("POST /api/v1/auth/invitations/lookup", () =>
      apiError(429, "too many attempts", undefined, { "Retry-After": "60" }),
    );
    renderAt(`/accept-invitation?token=${inviteToken.valid}`);
    await screen.findByText("Too many requests. Try again in 1 minute.");
    api.off("POST /api/v1/auth/invitations/lookup");
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await screen.findByRole("button", { name: "Create account" });
  });

  it("tells a signed-in user to sign out, and does not switch the account", async () => {
    api.state.signedIn = true;
    renderAt(`/accept-invitation?token=${inviteToken.valid}`);
    await screen.findByText(
      `You are signed in as ${user.name}. Sign out to accept this invitation.`,
    );
    expect(screen.queryByRole("button", { name: "Create account" })).toBeNull();
    expect(lookupCalls(api)).toHaveLength(0);

    fireEvent.click(screen.getByRole("button", { name: "Sign out" }));
    await screen.findByRole("button", { name: "Create account" });
    // The form comes from the token kept in memory; the address no longer has it.
    expect(location()).toBe("/accept-invitation");
    expect(api.called("POST /api/v1/auth/logout")).toHaveLength(1);
    expect(lookupCalls(api)[0]!.body).toEqual({ token: inviteToken.valid });
  });

  it("does not use the token anywhere but the two calls", async () => {
    await openValid();
    await submit();
    await screen.findByRole("heading", { name: "Sign in" });
    const others = api.calls.filter(
      (c) =>
        !c.path.startsWith("/api/v1/auth/invitations/") &&
        (c.path.includes(inviteToken.valid) ||
          JSON.stringify(c.body ?? "").includes(inviteToken.valid)),
    );
    expect(others).toEqual([]);
  });
});
