import type { AuthProvider, CheckResponse } from "@refinedev/core";
import type { QueryClient } from "@tanstack/react-query";
import * as authApi from "../api/auth";
import {
  fieldMessage,
  isRequestError,
  isUnreachable,
  tooManyAttempts,
  tooManyRequests,
  unreachableText,
} from "../api/errors";
import {
  clearCsrfToken,
  onForbidden,
  setActiveBranch,
  setCsrfToken,
  type RequestError,
} from "../api/http";
import type { Me, UpdateMeRequest } from "../api";
import { permissionsRoot } from "./access-control";

// Session state kept in memory: the identity returned by `GET /me`, and the
// request that is fetching it. The CSRF token lives in `api/http.ts`.
let identity: Me | undefined;
let inflight: Promise<Me> | undefined;
// Bumped by every sign-out, so a `/me` that was asked for before it cannot
// restore the identity and token of a session that has ended.
let generation = 0;

// Forget the signed-in user: on logout, on a 401, and between tests.
export function resetSession() {
  generation += 1;
  identity = undefined;
  inflight = undefined;
  clearCsrfToken();
  setActiveBranch(undefined);
}

// The query cache of the running app (`App.tsx` registers it). Refine keeps
// every data query under ["data", <provider>, <resource>, <action>, ...]
// (`keys().data()` in @refinedev/core), so one prefix covers all resources.
let dataCache: QueryClient | undefined;

export function registerDataCache(client: QueryClient | undefined) {
  dataCache = client;
}

// Forget every row the signed-in user was shown. A query that holds data and
// then fails with 401 keeps that error, and Refine's `useList` reports it
// again from an effect when the page next mounts, which would end the next
// session at once; and the next user must not see this user's rows. The same
// goes for the rows of the branch that was left: a request still on its way is
// cancelled first, so its answer is not written under the new branch's keys.
//
// The permissions of the branches go with it, except those of `keepBranch`
// (the one a page is about to show, whose query may already be running).
export function dropCachedData(keepBranch?: string) {
  void dataCache?.cancelQueries({ queryKey: ["data"] });
  dataCache?.removeQueries({ queryKey: ["data"] });
  const other = (query: { queryKey: readonly unknown[] }) =>
    query.queryKey[1] !== keepBranch;
  void dataCache?.cancelQueries({
    queryKey: permissionsRoot,
    predicate: other,
  });
  dataCache?.removeQueries({ queryKey: permissionsRoot, predicate: other });
  cacheBranch = undefined;
}

// The branch whose rows the cache holds. Refine keys its data by resource, not
// by branch, so rows read for one branch would be served to a page of another.
let cacheBranch: string | undefined;

// A page of this branch is about to render: the cache is emptied unless it
// already holds this branch's rows (or none).
export function adoptCache(branchId: string) {
  if (cacheBranch !== branchId) {
    dropCachedData(branchId);
    cacheBranch = branchId;
  }
}

// Whether `GET /me` has been asked again because a response said the active
// branch is no longer the user's. Once per page view: a second such answer
// only shows the page's own error, so a server that keeps saying it cannot
// start a loop. `BranchGate` calls `allowBranchRecheck` when a page view
// starts.
let branchRechecked = false;

// The same for the permissions: a 403 `forbidden` means a role may have
// changed while the page was open, so they are read again, once per page view.
let permissionsRechecked = false;

export function allowBranchRecheck() {
  branchRechecked = false;
  permissionsRechecked = false;
}

function recheckPermissions() {
  if (permissionsRechecked) {
    return;
  }
  permissionsRechecked = true;
  // After the response that said so has been handled: a read that is itself
  // the one being refused is still in flight now, and invalidating a query
  // that is fetching for the first time starts nothing.
  setTimeout(() => {
    void dataCache?.invalidateQueries({ queryKey: permissionsRoot });
  }, 0);
}

onForbidden(recheckPermissions);

function recheckBranches() {
  if (branchRechecked) {
    return;
  }
  branchRechecked = true;
  identity = undefined;
  void dataCache?.invalidateQueries({ queryKey: ["auth", "identity"] });
}

function remember(me: Me): Me {
  const { csrf_token: csrfToken, ...rest } = me;
  if (csrfToken !== undefined) {
    setCsrfToken(csrfToken);
  }
  identity = rest;
  return rest;
}

// `GET /me`; callers that ask while one is in flight share it. An answer that
// arrives after a sign-out is dropped and the question asked again.
function loadMe(): Promise<Me> {
  if (!inflight) {
    const asked = generation;
    const request: Promise<Me> = authApi
      .getMe()
      .then(
        ({ data }) => (asked === generation ? remember(data) : loadMe()),
        (error: unknown) => {
          if (asked !== generation) {
            return loadMe();
          }
          throw error;
        },
      )
      .finally(() => {
        if (inflight === request) {
          inflight = undefined;
        }
      });
    inflight = request;
  }
  return inflight;
}

function asRequestError(error: unknown): RequestError {
  return isRequestError(error)
    ? error
    : { statusCode: 0, message: "Network error" };
}

const maxPathLength = 1000;

function isLocalPath(value: string): boolean {
  if (
    value.length > maxPathLength ||
    value[0] !== "/" ||
    value[1] === "/" ||
    value[1] === "\\"
  ) {
    return false;
  }
  for (const char of value) {
    const code = char.charCodeAt(0);
    if (code < 0x20 || code === 0x7f) {
      return false;
    }
  }
  return true;
}

// A same-origin path: one leading slash, not `//host` or `/\host` (also once
// percent-decoded: Refine decodes `to` a second time), no control characters
// (a browser strips tabs and newlines from a URL), and not absurdly long.
export function safePath(to: unknown): string | undefined {
  if (typeof to !== "string" || !isLocalPath(to)) {
    return undefined;
  }
  try {
    if (!isLocalPath(decodeURIComponent(to))) {
      return undefined;
    }
  } catch {
    return undefined;
  }
  return to;
}

// The one place that decides what to do with a `to` query parameter, for the
// login page (with Refine's parsed value) and for `login`. `valid` is false
// when a `to` is present but is not a single safe path: an array or object
// (`to[0]=...`), a repeated `to`, an absolute URL, `//host`, ...
export function readTo(
  parsed: unknown,
  search: string,
): { valid: boolean; path?: string } {
  const raw = new URLSearchParams(search);
  const repeated = raw.getAll("to").length > 1;
  const nested = [...raw.keys()].some((key) => key.startsWith("to["));
  if (parsed === undefined && !repeated && !nested) {
    return { valid: true };
  }
  const path = safePath(parsed);
  if (repeated || nested || path === undefined) {
    return { valid: false };
  }
  return { valid: true, path };
}

function currentQuery(name: string): string | null {
  return new URLSearchParams(window.location.search).get(name);
}

function loginMessage(error: RequestError): string {
  if (isUnreachable(error)) {
    return unreachableText;
  }
  switch (error.statusCode) {
    case 401:
      return "Invalid email or password.";
    case 429:
      return tooManyAttempts(error.retryAfter);
    case 503:
      return "The server is busy. Try again in a moment.";
    default:
      return "Could not sign in. Try again.";
  }
}

function genericMessage(error: RequestError, fallback: string): string {
  if (isUnreachable(error)) {
    return unreachableText;
  }
  return error.statusCode === 503
    ? "The server is busy. Try again in a moment."
    : fallback;
}

export const authProvider = {
  async login({
    email,
    password,
    to,
  }: {
    email: string;
    password: string;
    to?: unknown;
  }) {
    try {
      await authApi.login({ email, password });
      await loadMe();
    } catch (error) {
      resetSession();
      return {
        success: false,
        error: {
          name: "Sign-in failed",
          message: loginMessage(asRequestError(error)),
        },
      };
    }
    return {
      success: true,
      redirectTo: readTo(to, window.location.search).path ?? "/",
    };
  },

  async logout() {
    try {
      await authApi.logout();
    } catch {
      // The session is forgotten here whether or not the server heard us.
    }
    resetSession();
    dropCachedData();
    return { success: true, redirectTo: "/login" };
  },

  async check(): Promise<CheckResponse> {
    try {
      await loadMe();
      return { authenticated: true };
    } catch (error) {
      const failure = asRequestError(error);
      if (failure.statusCode === 401) {
        resetSession();
        dropCachedData();
        return { authenticated: false, redirectTo: "/login", logout: true };
      }
      return {
        authenticated: false,
        error: {
          name: "Session check failed",
          message: genericMessage(failure, failure.message),
        },
      };
    }
  },

  async onError(error: unknown) {
    if (isRequestError(error) && error.statusCode === 401) {
      // After a sign-out Refine refetches every query on screen, and each
      // answers 401 too. One that arrives once the login page already says the
      // session ended has nothing to add, and a second redirect would drop
      // the `to` the first one carried.
      if (
        window.location.pathname === "/login" &&
        currentQuery("reason") === "expired"
      ) {
        return {};
      }
      dropCachedData();
      // Back to where the user was once they sign in again.
      const here = safePath(
        `${window.location.pathname}${window.location.search}`,
      );
      const back =
        here && !here.startsWith("/login")
          ? `&to=${encodeURIComponent(here)}`
          : "";
      return { logout: true, redirectTo: `/login?reason=expired${back}` };
    }
    if (
      isRequestError(error) &&
      error.statusCode === 403 &&
      error.message === "no access to this branch"
    ) {
      // The assignment may have been removed while the page was open: read
      // the user's branches again; `BranchGate` shows the answer.
      recheckBranches();
      return {};
    }
    // Any other 403 is shown by the caller and keeps the session; so is
    // anything else.
    return {};
  },

  async getIdentity(): Promise<Me> {
    return identity ?? loadMe();
  },

  // Refine's own permissions call is not used: `accessControlProvider` and
  // `useAccess` answer from `GET /auth/permissions`.
  async getPermissions() {
    return null;
  },

  async forgotPassword({ email }: { email: string }) {
    try {
      await authApi.forgotPassword({ email });
    } catch (error) {
      const failure = asRequestError(error);
      return {
        success: false,
        error: {
          name: "Request failed",
          message:
            failure.statusCode === 429
              ? tooManyRequests(failure.retryAfter)
              : genericMessage(
                  failure,
                  "Could not send the reset link. Try again.",
                ),
        },
      };
    }
    return {
      success: true,
      successNotification: {
        message: "If that address has an account, a reset link is on its way.",
      },
    };
  },

  // The page passes the token it read from the link; the address no longer
  // holds it by then (see `useLinkToken`).
  async updatePassword({
    password,
    token: given,
  }: {
    password: string;
    token?: string;
  }) {
    // `field` tells the page where to show it: the link (`token`), the
    // password field (`new_password`) or a general alert.
    const failed = (message: string, field?: "token" | "new_password") => ({
      success: false,
      error: { name: "Password reset failed", message },
      field,
    });
    const token = given || currentQuery("token");
    if (!token) {
      return failed("This reset link is incomplete.", "token");
    }
    try {
      await authApi.resetPassword({ token, new_password: password });
    } catch (error) {
      const failure = asRequestError(error);
      if (failure.statusCode === 422) {
        if (failure.errors?.token) {
          return failed("This reset link is invalid or has expired.", "token");
        }
        const weak = fieldMessage(failure, "new_password");
        if (weak) {
          return failed(weak, "new_password");
        }
      }
      if (failure.statusCode === 429) {
        return failed(tooManyRequests(failure.retryAfter));
      }
      return failed(
        genericMessage(failure, "Could not change the password. Try again."),
      );
    }
    return {
      success: true,
      redirectTo: "/login",
      successNotification: {
        message: "Password changed. Sign in with your new password.",
      },
    };
  },

  // Not part of Refine's `AuthProvider`: the profile page calls it directly.
  async updateIdentity(values: UpdateMeRequest): Promise<Me> {
    const { data } = await authApi.updateMe(values);
    // `PATCH /me` carries no csrf_token; the one held stays valid.
    identity = data;
    return data;
  },
} satisfies AuthProvider & {
  updateIdentity: (values: UpdateMeRequest) => Promise<Me>;
};
