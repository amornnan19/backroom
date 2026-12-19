import type { HttpError } from "@refinedev/core";
import type { ApiError } from "./index";

// The only place that calls `fetch`. Every API call goes through `request`.

// `fromApi` is false when a 5xx came with a body that is not the API's error
// shape: that is a proxy or a crashed server, not the API answering.
export type RequestError = HttpError & {
  retryAfter?: number;
  fromApi?: false;
};

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

type Options = {
  body?: unknown;
  // A multipart body (an upload). The browser writes its `Content-Type`, with
  // the boundary, so none is set here.
  form?: FormData;
  // Extra request headers (for example the active branch). A name the request
  // sets itself (`Accept`, `Content-Type`, `X-CSRF-Token`) is never taken from
  // here, whatever its case.
  headers?: Record<string, string>;
  query?: Record<string, string | number | boolean | undefined>;
  signal?: AbortSignal;
};

const ownHeaders = new Set(["accept", "content-type", "x-csrf-token"]);

const unsafeMethods = new Set<Method>(["POST", "PUT", "PATCH", "DELETE"]);

// The CSRF token lives in this variable only: never in localStorage,
// sessionStorage or a cookie, so a page reload asks `GET /me` for it again.
let csrfToken: string | undefined;

export function setCsrfToken(token: string) {
  csrfToken = token;
}

export function clearCsrfToken() {
  csrfToken = undefined;
}

// The branch the page in front of the user is about to read from or write to,
// set by `BranchGate` while a branch page is shown. Every request carries it
// as `X-Branch-Id` (a global route ignores it).
let activeBranch: string | undefined;

export function setActiveBranch(id: string | undefined) {
  activeBranch = id;
}

export function getActiveBranch(): string | undefined {
  return activeBranch;
}

// Told when a response says the caller may not do what they asked (403
// `forbidden`, or a 422 whose field message is `is not allowed`): their role may have changed while the page was open.
// `auth-provider.ts` reads the permissions again.
let forbiddenListener: (() => void) | undefined;

export function onForbidden(listener: (() => void) | undefined) {
  forbiddenListener = listener;
}

function parseApiError(value: unknown): ApiError | undefined {
  if (typeof value !== "object" || value === null) {
    return undefined;
  }
  const { statusCode, message, errors } = value as Record<string, unknown>;
  if (typeof statusCode !== "number" || typeof message !== "string") {
    return undefined;
  }
  const parsed: ApiError = { statusCode, message };
  if (typeof errors === "object" && errors !== null) {
    const fields = Object.entries(errors);
    if (
      fields.every(
        ([, messages]) =>
          Array.isArray(messages) &&
          messages.every((item) => typeof item === "string"),
      )
    ) {
      parsed.errors = errors as NonNullable<ApiError["errors"]>;
    }
  }
  return parsed;
}

function parseRetryAfter(header: string | null): number | undefined {
  if (header === null || header.trim() === "") {
    return undefined;
  }
  const seconds = Number(header);
  if (Number.isFinite(seconds)) {
    return seconds >= 0 ? seconds : undefined;
  }
  // An HTTP-date, as seconds from now.
  const at = Date.parse(header);
  return Number.isNaN(at)
    ? undefined
    : Math.max(0, Math.ceil((at - Date.now()) / 1000));
}

async function readJson(response: Response): Promise<unknown> {
  const text = await response.text();
  return text === "" ? undefined : JSON.parse(text);
}

async function toError(response: Response): Promise<RequestError> {
  let body: ApiError | undefined;
  try {
    body = parseApiError(await readJson(response));
  } catch {
    body = undefined;
  }
  // The status line is the truth; a body that says otherwise is ignored.
  const error: RequestError = {
    statusCode: response.status,
    message: body?.message ?? "Request failed",
  };
  if (!body && response.status >= 500) {
    error.fromApi = false;
  }
  if (body?.errors) {
    error.errors = body.errors;
  }
  const retryAfter = parseRetryAfter(response.headers.get("Retry-After"));
  if (retryAfter !== undefined) {
    error.retryAfter = retryAfter;
  }
  return error;
}

// A response that belongs to another branch is never used: a request is sent
// with the branch that was active then, and if another is active (or none)
// when the answer arrives, the caller gets the error an aborted request gives,
// which pages and Refine already treat as "nothing to show".
export async function request<T>(
  method: Method,
  path: string,
  options: Options = {},
): Promise<T> {
  const sentWith = activeBranch;
  const moved = () => sentWith !== undefined && sentWith !== activeBranch;
  const abandoned = () =>
    new DOMException("The request belongs to another branch.", "AbortError");
  let result: T;
  try {
    result = await send<T>(method, path, options, sentWith);
  } catch (error) {
    throw moved() ? abandoned() : error;
  }
  if (moved()) {
    throw abandoned();
  }
  return result;
}

async function send<T>(
  method: Method,
  path: string,
  { body, form, headers: extra, query, signal }: Options,
  branch: string | undefined,
): Promise<T> {
  // Only a path on this origin: a stray absolute URL would carry the CSRF
  // token (and the cookie, for the same site) somewhere else.
  if (!/^\/(?![/\\])/.test(path)) {
    throw new Error("request: path must start with a single /");
  }
  const headers: Record<string, string> = {};
  for (const [name, value] of Object.entries(extra ?? {})) {
    if (!ownHeaders.has(name.toLowerCase())) {
      headers[name] = value;
    }
  }
  headers["Accept"] = "application/json";
  if (branch !== undefined) {
    for (const name of Object.keys(headers)) {
      if (name.toLowerCase() === "x-branch-id") {
        delete headers[name];
      }
    }
    headers["X-Branch-Id"] = branch;
  }
  if (body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (unsafeMethods.has(method) && csrfToken !== undefined) {
    headers["X-CSRF-Token"] = csrfToken;
  }

  let url = path;
  if (query) {
    const params = new URLSearchParams();
    for (const [key, value] of Object.entries(query)) {
      if (value !== undefined) {
        params.set(key, String(value));
      }
    }
    const search = params.toString();
    if (search !== "") {
      url += `?${search}`;
    }
  }

  let response: Response;
  try {
    const init: RequestInit = {
      method,
      headers,
      credentials: "same-origin",
    };
    if (body !== undefined) {
      init.body = JSON.stringify(body);
    } else if (form !== undefined) {
      init.body = form;
    }
    if (signal) {
      init.signal = signal;
    }
    response = await fetch(url, init);
  } catch (error) {
    if (
      signal?.aborted ||
      (error instanceof DOMException && error.name === "AbortError")
    ) {
      throw error;
    }
    throw { statusCode: 0, message: "Network error" } satisfies RequestError;
  }

  if (!response.ok) {
    const error = await toError(response);
    if (
      (error.statusCode === 403 && error.message === "forbidden") ||
      // A field the caller may not write (`cost_price` without
      // `products:view_cost`): the same sign that a role has changed.
      (error.statusCode === 422 &&
        Object.values(error.errors ?? {}).some(
          (messages) =>
            Array.isArray(messages) && messages.includes("is not allowed"),
        ))
    ) {
      forbiddenListener?.();
    }
    throw error;
  }
  if (response.status === 204) {
    return undefined as T;
  }
  try {
    return (await readJson(response)) as T;
  } catch {
    throw {
      statusCode: response.status,
      message: "Request failed",
    } satisfies RequestError;
  }
}

// Sends one file as the `file` part of a multipart request. Errors are mapped
// like those of `request`.
export function upload<T>(
  path: string,
  file: Blob,
  signal?: AbortSignal,
): Promise<T> {
  const form = new FormData();
  form.append("file", file);
  return request<T>("POST", path, signal ? { form, signal } : { form });
}
