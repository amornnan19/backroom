import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  apiError,
  json,
  csrf,
  installFakeApi,
  password,
  user,
} from "../test/fake-api";
import { authProvider, readTo, resetSession, safePath } from "./auth-provider";

const credentials = { email: user.email, password };

function setLocation(url: string) {
  window.history.pushState({}, "", url);
}

describe("authProvider", () => {
  let api: ReturnType<typeof installFakeApi>;

  beforeEach(() => {
    resetSession();
    setLocation("/");
    api = installFakeApi();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  describe("login", () => {
    it("posts the credentials, then reads me and keeps the CSRF token", async () => {
      const result = await authProvider.login(credentials);

      expect(result).toEqual({ success: true, redirectTo: "/" });
      expect(api.calls.map((c) => `${c.method} ${c.path}`)).toEqual([
        "POST /api/v1/auth/login",
        "GET /api/v1/auth/me",
      ]);
      expect(api.calls[0]!.body).toEqual(credentials);

      // The token from GET /me is sent on the next unsafe request.
      await authProvider.updateIdentity({ name: "New name" });
      expect(
        api.called("PATCH /api/v1/auth/me")[0]!.headers.get("X-CSRF-Token"),
      ).toBe(csrf);
    });

    it("redirects to a same-origin `to`", async () => {
      const result = await authProvider.login({
        ...credentials,
        to: "/profile?x=1",
      });
      expect(result).toMatchObject({
        success: true,
        redirectTo: "/profile?x=1",
      });
    });

    it.each([
      "//evil.example",
      "https://evil.example",
      "/\\evil.example",
      "/\t/evil.example",
      "/%5Cevil.example",
      "javascript:alert(1)",
      "evil",
      `/${"a".repeat(2000)}`,
      ["//evil.example"],
      { a: "x" },
    ])("ignores the unsafe `to` %j", async (to) => {
      const result = await authProvider.login({ ...credentials, to });
      expect(result).toMatchObject({ success: true, redirectTo: "/" });
    });

    it("ignores a repeated `to` in the URL", async () => {
      setLocation("/login?to=/a&to=/b");
      const result = await authProvider.login({ ...credentials, to: "/a,/b" });
      expect(result).toMatchObject({ success: true, redirectTo: "/" });
    });

    it.each([
      [401, undefined, "Invalid email or password."],
      [429, "59", "Too many attempts. Try again in 1 minute."],
      [429, "61", "Too many attempts. Try again in 2 minutes."],
      [429, "900", "Too many attempts. Try again in 15 minutes."],
      [503, "5", "The server is busy. Try again in a moment."],
      [500, undefined, "Could not sign in. Try again."],
    ])(
      "fails with the message for status %i (Retry-After %s)",
      async (status, retry, message) => {
        api.on("POST /api/v1/auth/login", () =>
          apiError(
            status,
            "server text",
            undefined,
            retry ? { "Retry-After": retry } : {},
          ),
        );
        const result = await authProvider.login(credentials);
        expect(result).toEqual({
          success: false,
          error: { name: "Sign-in failed", message },
        });
      },
    );

    it("says the server cannot be reached when a proxy answers 502 with HTML", async () => {
      api.on(
        "POST /api/v1/auth/login",
        () => new Response("<html>bad gateway</html>", { status: 502 }),
      );
      const result = await authProvider.login(credentials);
      expect(result).toMatchObject({
        success: false,
        error: { message: "Cannot reach the server. Check your connection." },
      });
    });

    it("fails with the connection message when the server is unreachable", async () => {
      api.on("POST /api/v1/auth/login", () => {
        throw new TypeError("Failed to fetch");
      });
      const result = await authProvider.login(credentials);
      expect(result).toEqual({
        success: false,
        error: {
          name: "Sign-in failed",
          message: "Cannot reach the server. Check your connection.",
        },
      });
    });

    it("keeps the user signed out when GET me fails after a good login", async () => {
      api.on("GET /api/v1/auth/me", () => apiError(500, "oops"));
      const result = await authProvider.login(credentials);
      expect(result).toMatchObject({
        success: false,
        error: { message: "Could not sign in. Try again." },
      });
    });
  });

  describe("logout", () => {
    it("posts logout and clears the session", async () => {
      await authProvider.login(credentials);
      const result = await authProvider.logout();

      expect(result).toEqual({ success: true, redirectTo: "/login" });
      expect(
        api.called("POST /api/v1/auth/logout")[0]!.headers.get("X-CSRF-Token"),
      ).toBe(csrf);
      api.calls.length = 0;
      await authProvider.updateIdentity({ name: "x" }).catch(() => undefined);
      expect(api.calls[0]!.headers.has("X-CSRF-Token")).toBe(false);
    });

    it("clears the token even when the request fails", async () => {
      await authProvider.login(credentials);
      api.on("POST /api/v1/auth/logout", () => {
        throw new TypeError("Failed to fetch");
      });
      const result = await authProvider.logout();

      expect(result).toEqual({ success: true, redirectTo: "/login" });
      api.calls.length = 0;
      await authProvider.updateIdentity({ name: "x" }).catch(() => undefined);
      expect(api.calls[0]!.headers.has("X-CSRF-Token")).toBe(false);
    });
  });

  describe("check", () => {
    it("is authenticated on 200", async () => {
      api.state.signedIn = true;
      await expect(authProvider.check()).resolves.toEqual({
        authenticated: true,
      });
    });

    it("logs out and goes to /login on 401", async () => {
      await expect(authProvider.check()).resolves.toEqual({
        authenticated: false,
        redirectTo: "/login",
        logout: true,
      });
    });

    it("does not log out on a 500", async () => {
      api.on("GET /api/v1/auth/me", () => apiError(500, "oops"));
      const result = await authProvider.check();

      expect(result.authenticated).toBe(false);
      expect(result.logout).toBeUndefined();
      expect(result.redirectTo).toBeUndefined();
      expect(result.error).toMatchObject({ name: "Session check failed" });
    });

    it("clears the token on a 401 and asks again on the next call", async () => {
      await authProvider.login(credentials);
      api.state.signedIn = false;
      await authProvider.check();
      expect(api.called("GET /api/v1/auth/me")).toHaveLength(2);

      api.state.signedIn = true;
      await expect(authProvider.check()).resolves.toEqual({
        authenticated: true,
      });
      expect(api.called("GET /api/v1/auth/me")).toHaveLength(3);

      api.state.signedIn = false;
      await authProvider.check();
      api.calls.length = 0;
      await authProvider.updateIdentity({ name: "x" }).catch(() => undefined);
      expect(api.calls[0]!.headers.has("X-CSRF-Token")).toBe(false);
    });

    it("shares one request between concurrent calls", async () => {
      api.state.signedIn = true;
      const [a, b] = await Promise.all([
        authProvider.check(),
        authProvider.check(),
      ]);

      expect(a).toEqual({ authenticated: true });
      expect(b).toEqual({ authenticated: true });
      expect(api.called("GET /api/v1/auth/me")).toHaveLength(1);
    });
  });

  describe("a /me that outlives a sign-out", () => {
    it("does not restore the old identity or token", async () => {
      let release: (response: Response) => void = () => undefined;
      const other = {
        ...user,
        name: "Other User",
        email: "other@backroom.test",
      };
      let calls = 0;
      api.state.signedIn = true;
      api.on("GET /api/v1/auth/me", () => {
        calls += 1;
        if (calls === 1) {
          // The old session's answer, held back.
          return new Promise<Response>((resolve) => {
            release = resolve;
          });
        }
        return json(200, { data: { ...other, csrf_token: "other-csrf" } });
      });
      api.on("POST /api/v1/auth/login", () => json(200, { data: other }));

      const old = authProvider.check();
      await authProvider.logout();
      await authProvider.login({ email: other.email, password });
      release(json(200, { data: { ...user, csrf_token: csrf } }));
      await old;

      await expect(authProvider.getIdentity()).resolves.toMatchObject({
        name: "Other User",
      });
      api.calls.length = 0;
      await authProvider.updateIdentity({ name: "x" }).catch(() => undefined);
      expect(api.calls[0]!.headers.get("X-CSRF-Token")).toBe("other-csrf");
    });
  });

  describe("onError", () => {
    it("logs out on 401 and says why, with the page to return to", async () => {
      setLocation("/profile?x=1");
      await expect(
        authProvider.onError({ statusCode: 401, message: "x" }),
      ).resolves.toEqual({
        logout: true,
        redirectTo: "/login?reason=expired&to=%2Fprofile%3Fx%3D1",
      });
    });

    it("does not ask to return to the login page itself", async () => {
      setLocation("/login");
      await expect(
        authProvider.onError({ statusCode: 401, message: "x" }),
      ).resolves.toEqual({
        logout: true,
        redirectTo: "/login?reason=expired",
      });
    });

    it("does nothing once the login page already says the session ended", async () => {
      setLocation("/login?reason=expired&to=%2Fsuppliers");
      await expect(
        authProvider.onError({ statusCode: 401, message: "x" }),
      ).resolves.toEqual({});
    });

    it("keeps the session on 403", async () => {
      await expect(
        authProvider.onError({ statusCode: 403, message: "x" }),
      ).resolves.toEqual({});
    });

    it("does nothing on a 500 or something that is not an error", async () => {
      await expect(
        authProvider.onError({ statusCode: 500, message: "x" }),
      ).resolves.toEqual({});
      await expect(authProvider.onError(new Error("boom"))).resolves.toEqual(
        {},
      );
    });
  });

  describe("identity and permissions", () => {
    it("returns me without the CSRF token, fetching it once", async () => {
      api.state.signedIn = true;
      const first = await authProvider.getIdentity();
      const second = await authProvider.getIdentity();

      expect(first).toEqual(user);
      expect(first).not.toHaveProperty("csrf_token");
      expect(second).toEqual(user);
      expect(api.called("GET /api/v1/auth/me")).toHaveLength(1);
    });

    it("has no permissions yet", async () => {
      await expect(authProvider.getPermissions()).resolves.toBeNull();
    });

    it("updateIdentity patches me and stores the result", async () => {
      await authProvider.login(credentials);
      const updated = await authProvider.updateIdentity({
        name: "Renamed",
        locale: "th",
      });

      expect(api.called("PATCH /api/v1/auth/me")[0]!.body).toEqual({
        name: "Renamed",
        locale: "th",
      });
      expect(updated).toMatchObject({ name: "Renamed", locale: "th" });
      await expect(authProvider.getIdentity()).resolves.toMatchObject({
        name: "Renamed",
      });
    });
  });

  describe("forgotPassword", () => {
    it("succeeds with the neutral notification", async () => {
      const result = await authProvider.forgotPassword({ email: user.email });

      expect(api.called("POST /api/v1/auth/password/forgot")[0]!.body).toEqual({
        email: user.email,
      });
      expect(result).toEqual({
        success: true,
        successNotification: {
          message:
            "If that address has an account, a reset link is on its way.",
        },
      });
    });

    it("fails on 429 with the wait", async () => {
      api.on("POST /api/v1/auth/password/forgot", () =>
        apiError(429, "too many attempts", undefined, { "Retry-After": "900" }),
      );
      const result = await authProvider.forgotPassword({ email: user.email });

      expect(result).toMatchObject({
        success: false,
        error: { message: "Too many requests. Try again in 15 minutes." },
      });
    });
  });

  describe("updatePassword", () => {
    const reset = "/api/v1/auth/password/reset";

    it("fails without a token and makes no request", async () => {
      const result = await authProvider.updatePassword({
        password: "long enough pw",
      });

      expect(result).toMatchObject({
        success: false,
        error: { message: "This reset link is incomplete." },
      });
      expect(api.calls).toHaveLength(0);
    });

    it("posts the token from the URL and redirects to /login", async () => {
      setLocation("/reset-password?token=abc123");
      const result = await authProvider.updatePassword({
        password: "long enough pw",
      });

      expect(api.called(`POST ${reset}`)[0]!.body).toEqual({
        token: "abc123",
        new_password: "long enough pw",
      });
      expect(result).toEqual({
        success: true,
        redirectTo: "/login",
        successNotification: {
          message: "Password changed. Sign in with your new password.",
        },
      });
    });

    it("explains a 422 on the token", async () => {
      setLocation("/reset-password?token=abc123");
      api.on(`POST ${reset}`, () =>
        apiError(422, "validation failed", {
          token: ["is invalid or has expired"],
        }),
      );
      const result = await authProvider.updatePassword({
        password: "long enough pw",
      });

      expect(result).toMatchObject({
        success: false,
        error: { message: "This reset link is invalid or has expired." },
      });
    });

    it("shows the server's first message for new_password as a sentence", async () => {
      setLocation("/reset-password?token=abc123");
      api.on(`POST ${reset}`, () =>
        apiError(422, "validation failed", {
          new_password: ["must be at least 10 characters", "second"],
        }),
      );
      const result = await authProvider.updatePassword({ password: "short" });

      expect(result).toMatchObject({
        success: false,
        error: { message: "Must be at least 10 characters." },
      });
    });

    it("fails on 429 with the wait", async () => {
      setLocation("/reset-password?token=abc123");
      api.on(`POST ${reset}`, () =>
        apiError(429, "too many attempts", undefined, { "Retry-After": "120" }),
      );
      const result = await authProvider.updatePassword({
        password: "long enough pw",
      });

      expect(result).toMatchObject({
        success: false,
        error: { message: "Too many requests. Try again in 2 minutes." },
      });
    });
  });
});

describe("readTo", () => {
  it("accepts no `to` and a safe one", () => {
    expect(readTo(undefined, "")).toEqual({ valid: true });
    expect(readTo("/profile", "?to=%2Fprofile")).toEqual({
      valid: true,
      path: "/profile",
    });
  });

  it("refuses an unsafe, nested or repeated `to`", () => {
    expect(readTo("//evil.example", "?to=//evil.example").valid).toBe(false);
    expect(readTo(["/a"], "?to[0]=/a").valid).toBe(false);
    expect(readTo("/a,/b", "?to=/a&to=/b").valid).toBe(false);
    expect(readTo(undefined, "?to[a]=x").valid).toBe(false);
  });
});

describe("safePath", () => {
  it("accepts a path with a query and refuses anything else", () => {
    expect(safePath("/profile?x=1")).toBe("/profile?x=1");
    expect(safePath("/")).toBe("/");
    expect(safePath("//evil.example")).toBeUndefined();
    expect(safePath(null)).toBeUndefined();
    expect(safePath("")).toBeUndefined();
  });
});
