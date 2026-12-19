import { existsSync, readFileSync } from "node:fs";
import {
  Refine,
  useInvalidateAuthStore,
  useList,
  type DataProvider,
} from "@refinedev/core";
import { useNotificationProvider } from "@refinedev/antd";
import routerProvider from "@refinedev/react-router";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { App as AntdApp } from "antd";
import { BrowserRouter, Route, Routes } from "react-router";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from "vitest";
import App from "./App";
import { RequireAuth } from "./guards";
import { authProvider, resetSession } from "./providers/auth-provider";
import {
  apiError,
  csrf,
  installFakeApi,
  json,
  password,
  user,
} from "./test/fake-api";

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

function location() {
  return window.location.pathname + window.location.search;
}

async function type(label: string, value: string) {
  fireEvent.change(await screen.findByLabelText(label), { target: { value } });
}

function submit(name: string) {
  fireEvent.click(screen.getByRole("button", { name }));
}

describe("App", () => {
  let imageStub: Mock<(src: string) => void>;
  let api: ReturnType<typeof installFakeApi>;

  beforeEach(() => {
    // `fetch` is the fake API; the other ways out of the page fail the test.
    resetSession();
    api = installFakeApi({ signedIn: true });
    // Refine's telemetry sends its request through `new Image().src`.
    imageStub = vi.fn<(src: string) => void>();
    vi.stubGlobal(
      "Image",
      class {
        set src(value: string) {
          imageStub(value);
        }
      },
    );
    vi.stubGlobal("navigator", {
      ...window.navigator,
      sendBeacon: vi.fn(() => {
        throw new Error("sendBeacon must not be used");
      }),
    });
    vi.stubGlobal(
      "XMLHttpRequest",
      vi.fn(() => {
        throw new Error("XMLHttpRequest must not be used");
      }),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the layout title and the dashboard heading at /", async () => {
    renderAt("/");

    expect(
      await screen.findByRole("heading", { name: "Dashboard" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Backroom" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Nothing here yet.")).toBeInTheDocument();
  });

  it("renders the error page, not the dashboard, for an unknown path", async () => {
    renderAt("/no-such-page");

    expect(
      await screen.findByText("Sorry, the page you visited does not exist."),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "Dashboard" }),
    ).not.toBeInTheDocument();
  });

  it("makes no request but same-origin /api/ calls, and no beacon or image", async () => {
    renderAt("/");

    await screen.findByRole("heading", { name: "Dashboard" });
    expect(api.fetchMock).toHaveBeenCalled();
    for (const [input] of api.fetchMock.mock.calls) {
      const url = new URL(input, window.location.origin);
      expect(url.origin).toBe(window.location.origin);
      expect(url.pathname.startsWith("/api/")).toBe(true);
    }
    expect(XMLHttpRequest).not.toHaveBeenCalled();
    expect(imageStub).not.toHaveBeenCalled();
    expect(navigator.sendBeacon).not.toHaveBeenCalled();
  });

  it("labels the menu item Dashboard, not Dashboards", async () => {
    renderAt("/");

    const menu = await screen.findByRole("menu");
    expect(await within(menu).findByText("Dashboard")).toBeInTheDocument();
    expect(within(menu).queryByText("Dashboards")).not.toBeInTheDocument();
  });

  it("has one header landmark and one main landmark holding the page", async () => {
    renderAt("/");

    await screen.findByRole("heading", { name: "Dashboard" });
    expect(screen.getAllByRole("banner")).toHaveLength(1);
    const main = screen.getByRole("main");
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(
      within(main).getByRole("heading", { name: "Dashboard" }),
    ).toBeInTheDocument();
  });

  it("links the favicon from index.html", () => {
    const html = readFileSync("index.html", "utf8");
    expect(html).toContain(
      '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />',
    );
    expect(existsSync("public/favicon.svg")).toBe(true);
  });
  describe("route guard", () => {
    beforeEach(() => {
      api.state.signedIn = false;
    });

    it("sends a signed-out visitor at / to the login page", async () => {
      renderAt("/");

      expect(
        await screen.findByRole("button", { name: "Sign in" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/login?to=%2F");
      expect(
        screen.queryByRole("heading", { name: "Dashboard" }),
      ).not.toBeInTheDocument();
    });

    it("keeps the path and query in `to`", async () => {
      renderAt("/profile?x=1");

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toBe("/login?to=%2Fprofile%3Fx%3D1");
    });

    it("sends a signed-in user at /login to the dashboard", async () => {
      api.state.signedIn = true;
      renderAt("/login");

      expect(
        await screen.findByRole("heading", { name: "Dashboard" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/b/BKK");
    });

    it.each([
      ["an array", "to[0]=//evil.example"],
      ["an object", "to[a]=x"],
      ["a repeated to", "to=/a&to=/b"],
      ["a 2000-character to", `to=/${"a".repeat(2000)}`],
      ["a javascript: URL", "to=javascript:alert(1)"],
      ["a backslash after the slash", "to=/%5Cevil.example"],
      ["a protocol-relative URL", "to=//evil.example"],
      ["an encoded protocol-relative URL", "to=%2F%252Fevil.example"],
    ])(
      "drops %s from the login URL, and sign-in lands on /",
      async (_, query) => {
        renderAt(`/login?${query}`);
        await screen.findByRole("button", { name: "Sign in" });
        await waitFor(() => expect(location()).toBe("/login"));

        await type("Email", user.email);
        await type("Password", password);
        submit("Sign in");

        expect(
          await screen.findByRole("heading", { name: "Dashboard" }),
        ).toBeInTheDocument();
        expect(location()).toBe("/b/BKK");
      },
    );

    it("shows the login page without register, remember me or social buttons", async () => {
      renderAt("/login");

      await screen.findByRole("button", { name: "Sign in" });
      expect(screen.queryByText(/sign up/i)).not.toBeInTheDocument();
      expect(screen.queryByText(/remember me/i)).not.toBeInTheDocument();
      expect(
        screen.getByRole("link", { name: "Forgot password?" }),
      ).toHaveAttribute("href", "/forgot-password");
    });

    it("gives each auth page one main landmark and the right autocomplete", async () => {
      renderAt("/login");
      await screen.findByRole("button", { name: "Sign in" });
      expect(screen.getAllByRole("main")).toHaveLength(1);
      expect(screen.getByLabelText("Email")).toHaveAttribute(
        "autocomplete",
        "username",
      );
      expect(screen.getByLabelText("Password")).toHaveAttribute(
        "autocomplete",
        "current-password",
      );
      expect(screen.getByLabelText("Password")).not.toHaveAttribute(
        "placeholder",
      );
      cleanup();

      renderAt("/forgot-password");
      await screen.findByRole("button", { name: "Send reset link" });
      expect(screen.getAllByRole("main")).toHaveLength(1);
      cleanup();

      renderAt("/reset-password?token=abc");
      await screen.findByRole("button", { name: "Change password" });
      expect(screen.getAllByRole("main")).toHaveLength(1);
      expect(screen.getByLabelText("New password")).toHaveAttribute(
        "autocomplete",
        "new-password",
      );
      expect(screen.getByLabelText("Confirm new password")).toHaveAttribute(
        "autocomplete",
        "new-password",
      );
    });

    it("tells the user the session ended", async () => {
      renderAt("/login?reason=expired");

      expect(
        await screen.findByText("Your session has ended. Sign in again."),
      ).toBeInTheDocument();
    });
  });

  describe("a failing session check", () => {
    it("shows the unreachable result, not the login page, and Retry recovers", async () => {
      api.state.signedIn = true;
      let failing = true;
      api.on("GET /api/v1/auth/me", () =>
        failing
          ? apiError(500, "oops")
          : json(200, { data: { ...user, csrf_token: csrf } }),
      );
      renderAt("/profile");

      expect(
        await screen.findByText("Cannot reach the server"),
      ).toBeInTheDocument();
      expect(
        screen.getByText(
          "Your session is still active. Try again in a moment.",
        ),
      ).toBeInTheDocument();
      expect(location()).toBe("/profile");
      expect(
        screen.queryByRole("button", { name: "Sign in" }),
      ).not.toBeInTheDocument();

      failing = false;
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      expect(
        await screen.findByRole("heading", { name: "Profile" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/profile");
    });
  });

  describe("signing in and out", () => {
    beforeEach(() => {
      api.state.signedIn = false;
    });

    it("shows the refusal inline, keeps the email, clears the password and does not remount the form", async () => {
      renderAt("/login");
      await screen.findByRole("button", { name: "Sign in" });
      const formBefore = screen
        .getByRole("button", { name: "Sign in" })
        .closest("form");

      await type("Email", user.email);
      await type("Password", "not the password");
      submit("Sign in");

      const alert = await screen.findByRole("alert");
      expect(alert).toHaveTextContent("Invalid email or password.");
      // Refine re-checks the session after an attempt: give that time to land.
      await new Promise((resolve) => setTimeout(resolve, 100));
      expect(
        screen.getByRole("button", { name: "Sign in" }).closest("form"),
      ).toBe(formBefore);
      expect(screen.getByLabelText("Email")).toHaveValue(user.email);
      expect(screen.getByLabelText("Password")).toHaveValue("");
      expect(screen.getByLabelText("Password")).toHaveFocus();
      expect(location()).toBe("/login");
      // No toast and no full-screen spinner.
      expect(document.querySelector(".ant-notification")).toBeNull();
      expect(document.querySelector(".ant-spin-fullscreen")).toBeNull();
    });

    it("says the server cannot be reached when a proxy answers 502 with HTML", async () => {
      api.on(
        "POST /api/v1/auth/login",
        () => new Response("<html>bad gateway</html>", { status: 502 }),
      );
      renderAt("/login");
      await type("Email", user.email);
      await type("Password", password);
      submit("Sign in");

      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Cannot reach the server. Check your connection.",
      );
    });

    it("signs in, shows the dashboard and the user's name in the header", async () => {
      renderAt("/login");
      await screen.findByRole("button", { name: "Sign in" });

      await type("Email", user.email);
      await type("Password", password);
      submit("Sign in");

      expect(
        await screen.findByRole("heading", { name: "Dashboard" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/b/BKK");
      expect(
        await within(screen.getByRole("banner")).findByRole("button", {
          name: `Account menu, ${user.name}`,
        }),
      ).toBeInTheDocument();
    });

    it("returns to the page the visitor asked for", async () => {
      renderAt("/profile");
      await screen.findByRole("button", { name: "Sign in" });

      await type("Email", user.email);
      await type("Password", password);
      submit("Sign in");

      expect(
        await screen.findByRole("heading", { name: "Profile" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/profile");
    });

    it("signs out from the user menu and the session is gone", async () => {
      api.state.signedIn = true;
      renderAt("/");
      const trigger = await screen.findByRole("button", {
        name: `Account menu, ${user.name}`,
      });
      expect(trigger).toHaveAttribute("aria-haspopup", "menu");
      expect(trigger).toHaveAttribute("aria-expanded", "false");
      fireEvent.click(trigger);
      await waitFor(() =>
        expect(trigger).toHaveAttribute("aria-expanded", "true"),
      );
      fireEvent.click(
        await screen.findByRole("menuitem", { name: "Sign out" }),
      );

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.location.pathname).toBe("/login");
      expect(api.called("POST /api/v1/auth/logout")).toHaveLength(1);
      expect(api.state.signedIn).toBe(false);
      const me = await fetch("/api/v1/auth/me");
      expect(me.status).toBe(401);
    });

    it("has one way to sign out: the sider has no Logout", async () => {
      api.state.signedIn = true;
      renderAt("/");
      await screen.findByRole("heading", { name: "Dashboard" });

      expect(screen.queryByText("Logout")).not.toBeInTheDocument();
      expect(
        within(screen.getByRole("menu")).queryByText(/log ?out/i),
      ).not.toBeInTheDocument();
    });

    it("opens the profile page from a real link in the user menu", async () => {
      api.state.signedIn = true;
      renderAt("/");
      fireEvent.click(
        await screen.findByRole("button", {
          name: `Account menu, ${user.name}`,
        }),
      );
      const link = await screen.findByRole("link", { name: "Profile" });
      expect(link).toHaveAttribute("href", "/profile");
      fireEvent.click(link);

      expect(
        await screen.findByRole("heading", { name: "Profile" }),
      ).toBeInTheDocument();
      expect(location()).toBe("/profile");
    });
  });

  describe("password pages", () => {
    beforeEach(() => {
      api.state.signedIn = false;
    });

    it("replaces the form with the neutral answer after asking for a link", async () => {
      renderAt("/forgot-password");
      await screen.findByRole("button", { name: "Send reset link" });

      await type("Email", "nobody@backroom.test");
      submit("Send reset link");

      expect(await screen.findByText("Check your email")).toBeInTheDocument();
      expect(
        screen.getByText(
          "If that address has an account, a reset link is on its way.",
        ),
      ).toBeInTheDocument();
      expect(screen.queryByLabelText("Email")).not.toBeInTheDocument();
      expect(api.called("POST /api/v1/auth/password/forgot")[0]!.body).toEqual({
        email: "nobody@backroom.test",
      });
      expect(
        screen.getByRole("link", { name: "Back to sign in" }),
      ).toHaveAttribute("href", "/login");
    });

    it("shows the wait inline when asking for a link is throttled", async () => {
      api.on("POST /api/v1/auth/password/forgot", () =>
        apiError(429, "too many attempts", undefined, { "Retry-After": "61" }),
      );
      renderAt("/forgot-password");
      await type("Email", "nobody@backroom.test");
      submit("Send reset link");

      expect(await screen.findByRole("alert")).toHaveTextContent(
        "Too many requests. Try again in 2 minutes.",
      );
    });

    it("sets a new password from a reset link and goes to /login", async () => {
      renderAt("/reset-password?token=abc123");
      await screen.findByRole("button", { name: "Change password" });

      await type("New password", "a new long password");
      await type("Confirm new password", "a new long password");
      submit("Change password");

      expect(
        await screen.findByText(
          "Password changed. Sign in with your new password.",
        ),
      ).toBeInTheDocument();
      await screen.findByRole("button", { name: "Sign in" });
      expect(window.location.pathname).toBe("/login");
      expect(api.called("POST /api/v1/auth/password/reset")[0]!.body).toEqual({
        token: "abc123",
        new_password: "a new long password",
      });
    });

    it("removes the token from the address once it has been read", async () => {
      renderAt("/reset-password?token=abc123");
      await screen.findByRole("button", { name: "Change password" });

      expect(window.location.href).not.toContain("abc123");
      expect(window.location.pathname + window.location.search).toBe(
        "/reset-password",
      );
      // The form still works from the token in memory.
      await type("New password", "a new long password");
      await type("Confirm new password", "a new long password");
      submit("Change password");
      await screen.findByRole("button", { name: "Sign in" });
      expect(api.called("POST /api/v1/auth/password/reset")[0]!.body).toEqual({
        token: "abc123",
        new_password: "a new long password",
      });
    });

    it("catches a mismatched confirmation before asking the server", async () => {
      renderAt("/reset-password?token=abc123");
      await screen.findByRole("button", { name: "Change password" });

      await type("New password", "a new long password");
      await type("Confirm new password", "something else entirely");
      submit("Change password");

      expect(
        await screen.findByText("Passwords do not match."),
      ).toBeInTheDocument();
      expect(api.called("POST /api/v1/auth/password/reset")).toHaveLength(0);
    });

    it("replaces the form when the reset link is expired", async () => {
      api.on("POST /api/v1/auth/password/reset", () =>
        apiError(422, "validation failed", {
          token: ["is invalid or has expired"],
        }),
      );
      renderAt("/reset-password?token=old");
      await screen.findByRole("button", { name: "Change password" });

      await type("New password", "a new long password");
      await type("Confirm new password", "a new long password");
      submit("Change password");

      expect(
        await screen.findByText("This reset link is invalid or has expired."),
      ).toBeInTheDocument();
      expect(screen.queryByLabelText("New password")).not.toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: "Request a new link" }),
      ).toBeInTheDocument();
      expect(window.location.pathname).toBe("/reset-password");
    });

    it("shows a weak password on its field", async () => {
      api.on("POST /api/v1/auth/password/reset", () =>
        apiError(422, "validation failed", {
          new_password: ["must be at least 10 characters"],
        }),
      );
      renderAt("/reset-password?token=abc123");
      await type("New password", "short");
      await type("Confirm new password", "short");
      submit("Change password");

      expect(
        await screen.findByText("Must be at least 10 characters."),
      ).toBeInTheDocument();
    });

    it("shows no form without a token, and Request a new link goes to /forgot-password", async () => {
      renderAt("/reset-password");

      expect(
        await screen.findByText("This reset link is incomplete."),
      ).toBeInTheDocument();
      expect(screen.queryByLabelText("New password")).not.toBeInTheDocument();
      fireEvent.click(
        screen.getByRole("button", { name: "Request a new link" }),
      );
      await screen.findByRole("button", { name: "Send reset link" });
      expect(window.location.pathname).toBe("/forgot-password");
    });

    it("links back to the login page from the reset form", async () => {
      renderAt("/reset-password?token=abc123");

      expect(
        await screen.findByRole("link", { name: "Back to sign in" }),
      ).toHaveAttribute("href", "/login");
    });
  });

  describe("profile", () => {
    it("saves the name with the CSRF header and says so", async () => {
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Name", "  Renamed Owner ");
      submit("Save");

      expect(await screen.findByText("Profile saved.")).toBeInTheDocument();
      const [patch] = api.called("PATCH /api/v1/auth/me");
      expect(patch!.headers.get("X-CSRF-Token")).toBe(csrf);
      expect(patch!.body).toEqual({ name: "Renamed Owner", locale: "en" });
      // The header follows the saved name.
      expect(
        await within(screen.getByRole("banner")).findByRole("button", {
          name: "Account menu, Renamed Owner",
        }),
      ).toBeInTheDocument();
    });

    it("shows a 422 on the name field", async () => {
      api.on("PATCH /api/v1/auth/me", () =>
        apiError(422, "validation failed", {
          name: ["must not contain control characters"],
        }),
      );
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Name", "Someone");
      submit("Save");

      expect(
        await screen.findByText("Must not contain control characters."),
      ).toBeInTheDocument();
      expect(screen.queryByText("Profile saved.")).not.toBeInTheDocument();
    });

    it("refuses an empty name before asking the server", async () => {
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Name", "   ");
      submit("Save");

      expect(await screen.findByText("Name is required.")).toBeInTheDocument();
      expect(api.called("PATCH /api/v1/auth/me")).toHaveLength(0);
    });

    it("shows a wrong current password on its field", async () => {
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Current password", "not the password");
      await type("New password", "a new long password");
      submit("Change password");

      expect(
        await screen.findByText("Current password is incorrect."),
      ).toBeInTheDocument();
      expect(
        screen.queryByText(/Other devices have been signed out/),
      ).not.toBeInTheDocument();
    });

    it("changes the password, says so and clears the form", async () => {
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Current password", password);
      await type("New password", "a new long password");
      submit("Change password");

      expect(
        await screen.findByText(
          "Password changed. Other devices have been signed out.",
        ),
      ).toBeInTheDocument();
      expect(screen.getByLabelText("Current password")).toHaveValue("");
      expect(screen.getByLabelText("New password")).toHaveValue("");
      expect(
        api
          .called("POST /api/v1/auth/password")[0]!
          .headers.get("X-CSRF-Token"),
      ).toBe(csrf);
    });

    it("tells the user to wait when the password change is throttled", async () => {
      api.on("POST /api/v1/auth/password", () =>
        apiError(429, "too many attempts", undefined, { "Retry-After": "900" }),
      );
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Current password", password);
      await type("New password", "a new long password");
      submit("Change password");

      expect(
        await screen.findByText("Too many attempts. Try again in 15 minutes."),
      ).toBeInTheDocument();
      expect(window.location.pathname).toBe("/profile");
    });

    it("signs out when a save is answered with 401", async () => {
      api.on("PATCH /api/v1/auth/me", () => {
        api.state.signedIn = false;
        return apiError(401, "unauthorized");
      });
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Name", "Someone");
      submit("Save");

      await screen.findByRole("button", { name: "Sign in" });
      expect(location()).toBe("/login?reason=expired&to=%2Fprofile");
      expect(
        screen.getByText("Your session has ended. Sign in again."),
      ).toBeInTheDocument();
    });

    it("shows the API's message on a 403 and stays signed in", async () => {
      api.on("PATCH /api/v1/auth/me", () =>
        apiError(403, "invalid csrf token"),
      );
      renderAt("/profile");
      await screen.findByRole("heading", { name: "Profile" });

      await type("Name", "Someone");
      submit("Save");

      expect(
        await screen.findByText("Invalid csrf token."),
      ).toBeInTheDocument();
      expect(window.location.pathname).toBe("/profile");
      expect(api.called("POST /api/v1/auth/logout")).toHaveLength(0);
    });
  });

  describe("a session check that runs again", () => {
    function Probe() {
      const invalidate = useInvalidateAuthStore();
      return (
        <div>
          <input aria-label="Draft" />
          <button onClick={() => void invalidate()}>Recheck</button>
        </div>
      );
    }

    it("keeps the page and what was typed while the check is fetching", async () => {
      api.state.signedIn = true;
      window.history.pushState({}, "", "/anything");
      render(
        <BrowserRouter>
          <AntdApp>
            <Refine
              routerProvider={routerProvider}
              authProvider={authProvider}
              notificationProvider={useNotificationProvider}
              options={{ disableTelemetry: true }}
            >
              <RequireAuth>
                <Probe />
              </RequireAuth>
            </Refine>
          </AntdApp>
        </BrowserRouter>,
      );
      const input = await screen.findByLabelText("Draft");
      fireEvent.change(input, { target: { value: "half-typed" } });

      // The next check is slow, so the page is seen while it is fetching.
      let release: (response: Response) => void = () => undefined;
      api.on(
        "GET /api/v1/auth/me",
        () =>
          new Promise<Response>((resolve) => {
            release = resolve;
          }),
      );
      const before = api.called("GET /api/v1/auth/me").length;
      fireEvent.click(screen.getByRole("button", { name: "Recheck" }));
      await waitFor(() =>
        expect(api.called("GET /api/v1/auth/me").length).toBe(before + 1),
      );

      expect(screen.getByLabelText("Draft")).toBe(input);
      expect(input).toHaveValue("half-typed");
      expect(document.querySelector(".ant-spin-fullscreen")).toBeNull();
      release(json(200, { data: { ...user, csrf_token: csrf } }));
      await waitFor(() => expect(screen.getByLabelText("Draft")).toBe(input));
    });
  });

  describe("a failing query", () => {
    function failing(statusCode: number, message: string): DataProvider {
      const fail = async () => {
        throw { statusCode, message };
      };
      return {
        getList: fail,
        getOne: fail,
        create: fail,
        update: fail,
        deleteOne: fail,
        getApi: () => "",
      } as unknown as DataProvider;
    }

    function Things() {
      useList({ resource: "things", queryOptions: { retry: false } });
      return <div>things page</div>;
    }

    function renderQuery(dataProvider: DataProvider) {
      window.history.pushState({}, "", "/things");
      return render(
        <BrowserRouter>
          <AntdApp>
            <Refine
              routerProvider={routerProvider}
              authProvider={authProvider}
              dataProvider={dataProvider}
              notificationProvider={useNotificationProvider}
              resources={[{ name: "things", list: "/things" }]}
              options={{ disableTelemetry: true }}
            >
              <Routes>
                <Route path="/things" element={<Things />} />
                <Route path="/login" element={<div>login page</div>} />
              </Routes>
            </Refine>
          </AntdApp>
        </BrowserRouter>,
      );
    }

    it("shows a notification on 403 and keeps the user signed in", async () => {
      renderQuery(failing(403, "You may not list things"));

      expect(
        await screen.findByText("You may not list things"),
      ).toBeInTheDocument();
      expect(screen.getByText("things page")).toBeInTheDocument();
      expect(window.location.pathname).toBe("/things");
      expect(api.called("POST /api/v1/auth/logout")).toHaveLength(0);
    });

    it("signs out and goes to /login on 401", async () => {
      renderQuery(failing(401, "unauthorized"));

      expect(await screen.findByText("login page")).toBeInTheDocument();
      expect(window.location.pathname).toBe("/login");
      expect(api.called("POST /api/v1/auth/logout")).toHaveLength(1);
    });
  });
});
