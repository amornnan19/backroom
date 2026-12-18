import { vi } from "vitest";
import type { Me } from "../api";

// A stand-in for the API's authentication endpoints, installed as `fetch`.
// It records every call and keeps one flag: whether a session exists.

export const user: Me = {
  id: "0194a8f0-0000-7000-8000-000000000001",
  email: "owner@backroom.test",
  name: "Owner Example",
  locale: "en",
  branches: [],
};
export const password = "correct horse battery";
export const csrf = "test-csrf-token";

export type Call = {
  method: string;
  path: string;
  headers: Headers;
  body: unknown;
};

type Handler = (call: Call) => Response | Promise<Response>;

export function json(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

export function empty(status = 204): Response {
  return new Response(null, { status });
}

export function apiError(
  status: number,
  message: string,
  errors?: Record<string, string[]>,
  headers?: Record<string, string>,
): Response {
  return json(status, { statusCode: status, message, errors }, headers);
}

export function installFakeApi({ signedIn = false } = {}) {
  const state = { signedIn, name: user.name, locale: user.locale };
  const calls: Call[] = [];
  const overrides = new Map<string, Handler>();

  const me = (): Me => ({ ...user, name: state.name, locale: state.locale });
  const csrfOk = (call: Call) => call.headers.get("X-CSRF-Token") === csrf;

  const routes: Record<string, Handler> = {
    "POST /api/v1/auth/login": (call) => {
      const body = call.body as { email?: string; password?: string };
      if (body.email !== user.email || body.password !== password) {
        return apiError(401, "invalid email or password");
      }
      state.signedIn = true;
      return json(200, { data: me() });
    },
    "GET /api/v1/auth/me": () =>
      state.signedIn
        ? json(200, { data: { ...me(), csrf_token: csrf } })
        : apiError(401, "unauthorized"),
    // As the real API: the CSRF header is needed when a session is presented.
    "POST /api/v1/auth/logout": (call) => {
      if (state.signedIn && !csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      state.signedIn = false;
      return empty();
    },
    "PATCH /api/v1/auth/me": (call) => {
      if (!state.signedIn) {
        return apiError(401, "unauthorized");
      }
      if (!csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      const body = call.body as { name?: string; locale?: "th" | "en" };
      state.name = body.name ?? state.name;
      state.locale = body.locale ?? state.locale;
      return json(200, { data: me() });
    },
    "POST /api/v1/auth/password": (call) => {
      if (!state.signedIn) {
        return apiError(401, "unauthorized");
      }
      if (!csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      const body = call.body as { current_password?: string };
      return body.current_password === password
        ? empty()
        : apiError(422, "validation failed", {
            current_password: ["is incorrect"],
          });
    },
    "POST /api/v1/auth/password/forgot": () => empty(),
    "POST /api/v1/auth/password/reset": () => empty(),
  };

  const fetchMock = vi.fn(async (input: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const call: Call = {
      method,
      path: input,
      headers: new Headers(init.headers),
      body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
    };
    calls.push(call);
    const key = `${method} ${input}`;
    const handler = overrides.get(key) ?? routes[key];
    return handler ? handler(call) : apiError(404, "not found");
  });
  vi.stubGlobal("fetch", fetchMock);

  return {
    state,
    calls,
    fetchMock,
    // Replace the answer to one route, e.g. "PATCH /api/v1/auth/me".
    on(key: string, handler: Handler) {
      overrides.set(key, handler);
    },
    called(key: string) {
      return calls.filter((call) => `${call.method} ${call.path}` === key);
    },
  };
}
