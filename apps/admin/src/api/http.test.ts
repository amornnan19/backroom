import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { apiError, empty, json } from "../test/fake-api";
import { clearCsrfToken, request, setActiveBranch, setCsrfToken } from "./http";

const token = "secret-csrf-value";

describe("request", () => {
  const fetchMock = vi.fn();

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal("fetch", fetchMock);
    clearCsrfToken();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    localStorage.clear();
    sessionStorage.clear();
  });

  function lastInit(): RequestInit {
    return fetchMock.mock.calls[fetchMock.mock.calls.length - 1]![1];
  }

  function lastHeaders(): Headers {
    return new Headers(lastInit().headers);
  }

  it("sends same-origin credentials and accepts JSON", async () => {
    fetchMock.mockResolvedValue(json(200, { ok: true }));
    await request("GET", "/api/v1/auth/me");

    expect(lastInit().credentials).toBe("same-origin");
    expect(lastHeaders().get("Accept")).toBe("application/json");
  });

  it("sends a JSON body and Content-Type only when a body is given", async () => {
    fetchMock.mockResolvedValue(empty());
    await request("POST", "/x", { body: { a: 1 } });
    expect(lastInit().body).toBe('{"a":1}');
    expect(lastHeaders().get("Content-Type")).toBe("application/json");

    await request("POST", "/x");
    expect(lastInit().body).toBeUndefined();
    expect(lastHeaders().has("Content-Type")).toBe(false);
  });

  it("puts query parameters in the URL and skips undefined ones", async () => {
    fetchMock.mockResolvedValue(json(200, {}));
    await request("GET", "/x", { query: { a: 1, b: undefined, c: "d e" } });
    expect(fetchMock.mock.calls[0]![0]).toBe("/x?a=1&c=d+e");
  });

  it("sends X-CSRF-Token on unsafe methods when a token is held", async () => {
    setCsrfToken(token);
    fetchMock.mockResolvedValue(empty());
    for (const method of ["POST", "PUT", "PATCH", "DELETE"] as const) {
      await request(method, "/x");
      expect(lastHeaders().get("X-CSRF-Token")).toBe(token);
    }
  });

  it("never sends X-CSRF-Token on a safe method", async () => {
    setCsrfToken(token);
    fetchMock.mockResolvedValue(json(200, {}));
    await request("GET", "/x");
    expect(lastHeaders().has("X-CSRF-Token")).toBe(false);
  });

  it("sends no token on an unsafe method when none is held", async () => {
    fetchMock.mockResolvedValue(empty());
    await request("POST", "/x");
    expect(lastHeaders().has("X-CSRF-Token")).toBe(false);

    setCsrfToken(token);
    clearCsrfToken();
    await request("POST", "/x");
    expect(lastHeaders().has("X-CSRF-Token")).toBe(false);
  });

  it("resolves 204 to undefined and 200 to the parsed body", async () => {
    fetchMock.mockResolvedValueOnce(empty());
    await expect(request("POST", "/x")).resolves.toBeUndefined();
    fetchMock.mockResolvedValueOnce(json(200, { data: { id: 1 } }));
    await expect(request("GET", "/x")).resolves.toEqual({ data: { id: 1 } });
  });

  it("rejects a 422 with statusCode, message and errors", async () => {
    fetchMock.mockResolvedValue(
      apiError(422, "validation failed", { name: ["is required"] }),
    );
    await expect(request("PATCH", "/x")).rejects.toEqual({
      statusCode: 422,
      message: "validation failed",
      errors: { name: ["is required"] },
    });
  });

  it("reads Retry-After from a 429", async () => {
    fetchMock.mockResolvedValue(
      apiError(429, "too many attempts", undefined, { "Retry-After": "900" }),
    );
    await expect(request("POST", "/x")).rejects.toMatchObject({
      statusCode: 429,
      retryAfter: 900,
    });
  });

  it("has no retryAfter when the header is absent or not a number", async () => {
    fetchMock.mockResolvedValueOnce(apiError(500, "oops"));
    await expect(request("GET", "/x")).rejects.not.toHaveProperty("retryAfter");
    fetchMock.mockResolvedValueOnce(
      apiError(503, "busy", undefined, { "Retry-After": "soon" }),
    );
    await expect(request("GET", "/x")).rejects.not.toHaveProperty("retryAfter");
  });

  it("rejects with 'Request failed' when the error body is not the API's", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response("<html>bad gateway</html>", { status: 502 }),
    );
    await expect(request("GET", "/x")).rejects.toEqual({
      statusCode: 502,
      message: "Request failed",
      fromApi: false,
    });
    fetchMock.mockResolvedValueOnce(json(500, { unexpected: true }));
    await expect(request("GET", "/x")).rejects.toEqual({
      statusCode: 500,
      message: "Request failed",
      fromApi: false,
    });
  });

  it("does not mark a 4xx with a foreign body, or any API error, as not from the API", async () => {
    fetchMock.mockResolvedValueOnce(new Response("nope", { status: 404 }));
    await expect(request("GET", "/x")).rejects.toEqual({
      statusCode: 404,
      message: "Request failed",
    });
    fetchMock.mockResolvedValueOnce(apiError(503, "server busy"));
    await expect(request("GET", "/x")).rejects.toEqual({
      statusCode: 503,
      message: "server busy",
    });
  });

  it("takes statusCode from the response, not from a body that disagrees", async () => {
    fetchMock.mockResolvedValue(
      json(429, { statusCode: 200, message: "slow down" }),
    );
    await expect(request("GET", "/x")).rejects.toMatchObject({
      statusCode: 429,
      message: "slow down",
    });
  });

  it("reads Retry-After given as an HTTP-date as seconds from now", async () => {
    const inTwoMinutes = new Date(Date.now() + 120_000).toUTCString();
    fetchMock.mockResolvedValueOnce(
      apiError(429, "wait", undefined, { "Retry-After": inTwoMinutes }),
    );
    const error = await request("GET", "/x").catch((e: unknown) => e);
    const seconds = (error as { retryAfter: number }).retryAfter;
    expect(seconds).toBeGreaterThanOrEqual(118);
    expect(seconds).toBeLessThanOrEqual(120);

    const past = new Date(Date.now() - 60_000).toUTCString();
    fetchMock.mockResolvedValueOnce(
      apiError(429, "wait", undefined, { "Retry-After": past }),
    );
    await expect(request("GET", "/x")).rejects.toMatchObject({
      retryAfter: 0,
    });
  });

  it.each([
    "https://evil.example/x",
    "//evil.example",
    "/\\evil.example",
    "x",
    "",
  ])("refuses the path %j before any fetch", async (path) => {
    setCsrfToken(token);
    await expect(request("POST", path)).rejects.toThrow(
      "path must start with a single /",
    );
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("rethrows an abort unchanged, never as a network failure", async () => {
    const controller = new AbortController();
    const abort = new DOMException("aborted", "AbortError");
    fetchMock.mockImplementation(() => {
      controller.abort();
      return Promise.reject(abort);
    });
    await expect(
      request("GET", "/x", { signal: controller.signal }),
    ).rejects.toBe(abort);

    // Even without a signal of ours, an AbortError is not "cannot reach".
    fetchMock.mockRejectedValueOnce(abort);
    await expect(request("GET", "/x")).rejects.toBe(abort);
  });

  it("rejects a network failure with statusCode 0", async () => {
    fetchMock.mockRejectedValue(new TypeError("Failed to fetch"));
    await expect(request("GET", "/x")).rejects.toEqual({
      statusCode: 0,
      message: "Network error",
    });
  });

  it("never writes the token to localStorage, sessionStorage or a cookie", async () => {
    setCsrfToken(token);
    fetchMock.mockResolvedValue(empty());
    await request("POST", "/x", { body: { a: 1 } });

    const stored = [
      ...Object.entries(localStorage),
      ...Object.entries(sessionStorage),
    ].flat();
    expect(stored.join()).not.toContain(token);
    expect(localStorage).toHaveLength(0);
    expect(sessionStorage).toHaveLength(0);
    expect(document.cookie).not.toContain(token);
    expect(document.cookie).toBe("");
  });
});

describe("the active branch", () => {
  const fetchMock = vi.fn();
  const bkk = "0194a8f0-0000-7000-8000-0000000000b1";
  const cnx = "0194a8f0-0000-7000-8000-0000000000b2";

  beforeEach(() => {
    fetchMock.mockReset();
    vi.stubGlobal("fetch", fetchMock);
    clearCsrfToken();
    setActiveBranch(undefined);
  });

  afterEach(() => {
    vi.unstubAllGlobals();
    setActiveBranch(undefined);
  });

  const sentHeaders = (n = 0) =>
    new Headers(fetchMock.mock.calls[n]![1].headers);

  // A fetch whose answer is given by the test, after the branch has moved.
  function pending() {
    let answer!: (response: Response) => void;
    fetchMock.mockReturnValue(
      new Promise<Response>((resolve) => (answer = resolve)),
    );
    return (response: Response) => answer(response);
  }

  it("sends X-Branch-Id while a branch is active, and not otherwise", async () => {
    fetchMock.mockImplementation(async () => json(200, {}));
    await request("GET", "/x");
    setActiveBranch(bkk);
    await request("GET", "/x");
    setActiveBranch(undefined);
    await request("GET", "/x");

    expect(sentHeaders(0).has("X-Branch-Id")).toBe(false);
    expect(sentHeaders(1).get("X-Branch-Id")).toBe(bkk);
    expect(sentHeaders(2).has("X-Branch-Id")).toBe(false);
  });

  it("sends it on unsafe methods too, and a caller's own value does not replace it", async () => {
    fetchMock.mockResolvedValue(empty());
    setActiveBranch(bkk);
    await request("DELETE", "/x", { headers: { "x-branch-id": cnx } });

    expect(sentHeaders().get("X-Branch-Id")).toBe(bkk);
  });

  it("drops a response that arrives after another branch became active, as an abort", async () => {
    setActiveBranch(bkk);
    const answer = pending();
    const result = request("GET", "/x");
    setActiveBranch(cnx);
    answer(json(200, { rows: ["bangkok"] }));

    await expect(result).rejects.toMatchObject({ name: "AbortError" });
  });

  it("drops an error answer, and a failed fetch, of another branch the same way", async () => {
    setActiveBranch(bkk);
    const answer = pending();
    const refused = request("GET", "/x");
    setActiveBranch(cnx);
    answer(apiError(403, "no access to this branch"));
    await expect(refused).rejects.toMatchObject({ name: "AbortError" });

    setActiveBranch(bkk);
    fetchMock.mockReset();
    let fail!: (error: Error) => void;
    fetchMock.mockReturnValue(
      new Promise<Response>((_, reject) => (fail = reject)),
    );
    const broken = request("GET", "/x");
    setActiveBranch(undefined);
    fail(new TypeError("Failed to fetch"));
    await expect(broken).rejects.toMatchObject({ name: "AbortError" });
  });

  it("keeps a response that arrives while the same branch is still active", async () => {
    setActiveBranch(bkk);
    const answer = pending();
    const result = request<{ ok: boolean }>("GET", "/x");
    setActiveBranch(bkk);
    answer(json(200, { ok: true }));

    await expect(result).resolves.toEqual({ ok: true });
  });

  it("does not drop an answer to a request that carried no branch", async () => {
    const answer = pending();
    const result = request<{ ok: boolean }>("GET", "/x");
    setActiveBranch(bkk);
    answer(json(200, { ok: true }));

    await expect(result).resolves.toEqual({ ok: true });
  });
});
