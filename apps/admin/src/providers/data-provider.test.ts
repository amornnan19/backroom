import type { CrudFilter, HttpError } from "@refinedev/core";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { clearCsrfToken, setCsrfToken } from "../api/http";
import { apiError, csrf, json } from "../test/fake-api";
import { createCursorDataProvider, createDataProvider } from "./data-provider";

type Seen = {
  method: string;
  path: string;
  query: URLSearchParams;
  body: unknown;
  headers: Headers;
};

// A stand-in for fetch that records each request and answers with `reply`.
function fakeFetch(reply: (seen: Seen) => Response | Promise<Response>) {
  const seen: Seen[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: string, init: RequestInit = {}) => {
      const [path = "", search = ""] = input.split("?");
      const call: Seen = {
        method: init.method ?? "GET",
        path,
        query: new URLSearchParams(search),
        body: typeof init.body === "string" ? JSON.parse(init.body) : undefined,
        headers: new Headers(init.headers),
      };
      seen.push(call);
      return reply(call);
    }),
  );
  return seen;
}

const rows = (n: number, from = 0) =>
  Array.from({ length: n }, (_, i) => ({ id: `id-${from + i}` }));

// Rejection value of a promise that is expected to fail.
async function failure(promise: Promise<unknown>): Promise<HttpError> {
  try {
    await promise;
  } catch (error) {
    return error as HttpError;
  }
  throw new Error("expected a rejection");
}

const list = createDataProvider();

beforeEach(() => {
  clearCsrfToken();
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("getApiUrl", () => {
  it("returns the base, without a trailing slash", () => {
    expect(list.getApiUrl()).toBe("/api/v1");
    expect(createDataProvider({ apiUrl: "/api/v2/" }).getApiUrl()).toBe(
      "/api/v2",
    );
  });
});

describe("getList", () => {
  it("asks for page 1 and 20 rows by default and returns data and total", async () => {
    const seen = fakeFetch(() => json(200, { data: rows(2), total: 2 }));

    const result = await list.getList({ resource: "products" });

    expect(seen).toHaveLength(1);
    expect(seen[0]!.method).toBe("GET");
    expect(seen[0]!.path).toBe("/api/v1/products");
    expect(Object.fromEntries(seen[0]!.query)).toEqual({
      page: "1",
      per_page: "20",
    });
    expect(result).toEqual({ data: rows(2), total: 2 });
  });

  it("sends the page and page size it is given", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    await list.getList({
      resource: "products",
      pagination: { currentPage: 3, pageSize: 50, mode: "server" },
    });
    expect(seen[0]!.query.get("page")).toBe("3");
    expect(seen[0]!.query.get("per_page")).toBe("50");
  });

  it("builds sort from several sorters, - for descending", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    await list.getList({
      resource: "products",
      sorters: [
        { field: "created_at", order: "desc" },
        { field: "name", order: "asc" },
      ],
    });
    expect(seen[0]!.query.get("sort")).toBe("-created_at,name");
  });

  it("sends only the first three sorters", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    await list.getList({
      resource: "products",
      sorters: [
        { field: "a", order: "asc" },
        { field: "b", order: "desc" },
        { field: "c", order: "asc" },
        { field: "d", order: "asc" },
      ],
    });
    expect(seen[0]!.query.get("sort")).toBe("a,-b,c");
  });

  it("sends a nested or group as the exact JSON", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    const filters: CrudFilter[] = [
      { field: "status", operator: "eq", value: "active" },
      {
        operator: "or",
        key: "q",
        value: [
          { field: "name", operator: "contains", value: "tea" },
          {
            operator: "and",
            value: [
              { field: "price", operator: "gte", value: 10 },
              { field: "sku", operator: "in", value: ["a", "b"] },
            ],
          },
        ],
      },
    ];
    await list.getList({ resource: "products", filters });
    expect(seen[0]!.query.get("filters")).toBe(JSON.stringify(filters));
    expect(JSON.parse(seen[0]!.query.get("filters")!)).toEqual(filters);
  });

  it("omits sort and filters when there are none (an empty one is a 422)", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    await list.getList({ resource: "products", sorters: [], filters: [] });
    expect(seen[0]!.query.has("sort")).toBe(false);
    expect(seen[0]!.query.has("filters")).toBe(false);
    expect(seen[0]!.path).not.toContain("?sort");
  });

  it("reads every page of 100 when paging is off", async () => {
    const seen = fakeFetch(({ query }) => {
      const page = Number(query.get("page"));
      const n = page < 3 ? 100 : 50;
      return json(200, { data: rows(n, (page - 1) * 100), total: 250 });
    });

    const result = await list.getList({
      resource: "products",
      pagination: { mode: "off" },
      sorters: [{ field: "name", order: "asc" }],
    });

    expect(seen.map((s) => s.query.get("page"))).toEqual(["1", "2", "3"]);
    expect(seen.every((s) => s.query.get("per_page") === "100")).toBe(true);
    expect(seen.every((s) => s.query.get("sort") === "name")).toBe(true);
    expect(result.data).toHaveLength(250);
    expect(result.total).toBe(250);
  });

  it("treats client mode as off", async () => {
    const seen = fakeFetch(({ query }) =>
      json(200, {
        data: rows(query.get("page") === "1" ? 100 : 20),
        total: 120,
      }),
    );
    const result = await list.getList({
      resource: "products",
      pagination: { mode: "client", pageSize: 10 },
    });
    expect(seen).toHaveLength(2);
    expect(result.data).toHaveLength(120);
  });

  it("rejects when paging is off and there are over 1000 rows", async () => {
    const seen = fakeFetch(() => json(200, { data: rows(100), total: 1001 }));
    const error = await failure(
      list.getList({ resource: "products", pagination: { mode: "off" } }),
    );
    expect(error).toEqual({
      statusCode: 400,
      message: "Too many rows to load at once (limit 1000).",
    });
    expect(seen).toHaveLength(1);
  });

  it("allows exactly 1000 rows when paging is off", async () => {
    const seen = fakeFetch(({ query }) =>
      json(200, {
        data: rows(100, (Number(query.get("page")) - 1) * 100),
        total: 1000,
      }),
    );
    const result = await list.getList({
      resource: "products",
      pagination: { mode: "off" },
    });
    expect(seen).toHaveLength(10);
    expect(result.data).toHaveLength(1000);
  });

  it("rejects oversized filters without a request", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    const filters: CrudFilter[] = [
      { field: "name", operator: "eq", value: "x".repeat(8200) },
    ];
    const error = await failure(
      list.getList({ resource: "products", filters }),
    );
    expect(error).toEqual({
      statusCode: 400,
      message: "Too many filter conditions.",
    });
    expect(seen).toHaveLength(0);
  });

  it("counts filter size in bytes, not characters", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    // 3000 characters of 3 bytes each: under 8192 characters, over 8192 bytes.
    const filters: CrudFilter[] = [
      { field: "name", operator: "eq", value: "ก".repeat(3000) },
    ];
    const error = await failure(
      list.getList({ resource: "products", filters }),
    );
    expect(error.message).toBe("Too many filter conditions.");
    expect(seen).toHaveLength(0);
  });

  it("uses meta.path in place of the resource name", async () => {
    const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
    await list.getList({
      resource: "stock",
      meta: { path: "/inventory/movements" },
    });
    expect(seen[0]!.path).toBe("/api/v1/inventory/movements");
  });

  it.each(["inventory", "//evil.example/x", "/\\evil"])(
    "rejects meta.path %s without a request",
    async (path) => {
      const seen = fakeFetch(() => json(200, { data: [], total: 0 }));
      const error = await failure(
        list.getList({ resource: "stock", meta: { path } }),
      );
      expect(error.statusCode).toBe(400);
      expect(seen).toHaveLength(0);
    },
  );
});

describe("getOne", () => {
  it("encodes the id and unwraps data", async () => {
    const seen = fakeFetch(() => json(200, { data: { id: "a b?c" } }));
    const result = await list.getOne({ resource: "products", id: "a b?c" });
    expect(seen[0]!.method).toBe("GET");
    expect(seen[0]!.path).toBe("/api/v1/products/a%20b%3Fc");
    expect(result).toEqual({ data: { id: "a b?c" } });
  });

  // An id is one path segment: `.` and `..` would be resolved into another
  // path, a slash or backslash would start a new segment.
  it.each([".", "..", "a/b", "a\\b", "../x", "/"])(
    "refuses the id %j with a 400 before any request",
    async (id) => {
      const seen = fakeFetch(() => json(200, { data: {} }));
      const calls = [
        () => list.getOne({ resource: "products", id }),
        () => list.update({ resource: "products", id, variables: {} }),
        () => list.deleteOne({ resource: "products", id }),
      ];
      for (const call of calls) {
        expect(await failure(call())).toMatchObject({ statusCode: 400 });
      }
      expect(seen).toHaveLength(0);
    },
  );

  it("sends an id that merely contains dots", async () => {
    const seen = fakeFetch(() => json(200, { data: {} }));
    await list.getOne({ resource: "products", id: "..a" });
    expect(seen[0]!.path).toBe("/api/v1/products/..a");
  });
});

describe("the abort signal", () => {
  // The init of each fetch, to see the signal that reached it.
  function fetchInits() {
    const inits: RequestInit[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_input: string, init: RequestInit = {}) => {
        inits.push(init);
        return json(200, { data: [], total: 0 });
      }),
    );
    return inits;
  }

  it("reaches fetch from a list, a record and many records", async () => {
    const inits = fetchInits();
    const { signal } = new AbortController();

    await list.getList({ resource: "products", meta: { signal } });
    await list.getOne({ resource: "products", id: "a", meta: { signal } });
    await list.getMany({ resource: "products", ids: ["a"], meta: { signal } });

    expect(inits).toHaveLength(3);
    for (const init of inits) {
      expect(init.signal).toBe(signal);
    }
  });

  it("reaches fetch from the cursor provider too", async () => {
    const inits = fetchInits();
    const { signal } = new AbortController();

    await createCursorDataProvider().getList({
      resource: "stock-movements",
      meta: { signal },
    });

    expect(inits[0]!.signal).toBe(signal);
  });

  it("is not sent with a write", async () => {
    const inits = fetchInits();
    const { signal } = new AbortController();

    await list.update({
      resource: "products",
      id: "a",
      variables: {},
      meta: { signal },
    });

    expect(inits[0]!.signal).toBeUndefined();
  });

  it("makes an aborted request reject with the AbortError, not a network error", async () => {
    const controller = new AbortController();
    vi.stubGlobal(
      "fetch",
      vi.fn(
        (_input: string, init: RequestInit = {}) =>
          new Promise((_resolve, reject) => {
            init.signal?.addEventListener("abort", () =>
              reject(new DOMException("aborted", "AbortError")),
            );
          }),
      ),
    );

    const pending = failure(
      list.getList({
        resource: "products",
        meta: { signal: controller.signal },
      }),
    );
    controller.abort();

    expect(await pending).toMatchObject({ name: "AbortError" });
  });
});

describe("getMany", () => {
  const getMany = list.getMany;

  it("sends ids de-duplicated, comma separated", async () => {
    const seen = fakeFetch(() => json(200, { data: rows(2) }));
    const result = await getMany({
      resource: "products",
      ids: ["u1", "u2", "u1", 3, "3"],
    });
    expect(seen).toHaveLength(1);
    expect(seen[0]!.path).toBe("/api/v1/products");
    expect([...seen[0]!.query.keys()]).toEqual(["ids"]);
    expect(seen[0]!.query.get("ids")).toBe("u1,u2,3");
    expect(result.data).toEqual(rows(2));
  });

  it("splits 250 ids into three requests and joins the rows", async () => {
    const seen = fakeFetch(({ query }) =>
      json(200, {
        data: query
          .get("ids")!
          .split(",")
          .map((id) => ({ id })),
      }),
    );
    const ids = Array.from({ length: 250 }, (_, i) => `u${i}`);
    const result = await getMany({ resource: "products", ids });
    expect(seen.map((s) => s.query.get("ids")!.split(",").length)).toEqual([
      100, 100, 50,
    ]);
    expect(result.data).toHaveLength(250);
  });

  it("makes no request for an empty list", async () => {
    const seen = fakeFetch(() => json(200, { data: [] }));
    const result = await getMany({ resource: "products", ids: [] });
    expect(seen).toHaveLength(0);
    expect(result).toEqual({ data: [] });
  });
});

describe("writes", () => {
  it("create posts the variables", async () => {
    const seen = fakeFetch(() => json(201, { data: { id: "n1" } }));
    const result = await list.create({
      resource: "products",
      variables: { name: "Tea" },
    });
    expect(seen[0]!.method).toBe("POST");
    expect(seen[0]!.path).toBe("/api/v1/products");
    expect(seen[0]!.body).toEqual({ name: "Tea" });
    expect(result).toEqual({ data: { id: "n1" } });
  });

  it("update patches the variables unchanged, version included", async () => {
    const seen = fakeFetch(() =>
      json(200, { data: { id: "u 1", version: 4 } }),
    );
    const result = await list.update({
      resource: "products",
      id: "u 1",
      variables: { name: "Tea", version: 3 },
    });
    expect(seen[0]!.method).toBe("PATCH");
    expect(seen[0]!.path).toBe("/api/v1/products/u%201");
    expect(seen[0]!.body).toEqual({ name: "Tea", version: 3 });
    expect(result).toEqual({ data: { id: "u 1", version: 4 } });
  });

  it("deleteOne sends no body without variables", async () => {
    const seen = fakeFetch(() => json(200, { data: { id: "u1" } }));
    const result = await list.deleteOne({ resource: "products", id: "u1" });
    expect(seen[0]!.method).toBe("DELETE");
    expect(seen[0]!.path).toBe("/api/v1/products/u1");
    expect(seen[0]!.body).toBeUndefined();
    expect(seen[0]!.headers.has("Content-Type")).toBe(false);
    expect(result).toEqual({ data: { id: "u1" } });
  });

  it("deleteOne sends a body when variables are given", async () => {
    const seen = fakeFetch(() => json(200, { data: { id: "u1" } }));
    await list.deleteOne({
      resource: "products",
      id: "u1",
      variables: { version: 2 },
    });
    expect(seen[0]!.body).toEqual({ version: 2 });
  });
});

describe("bulk", () => {
  it("createMany posts {items}", async () => {
    const seen = fakeFetch(() => json(201, { data: rows(2) }));
    const result = await list.createMany({
      resource: "products",
      variables: [{ name: "a" }, { name: "b" }],
    });
    expect(seen[0]!.method).toBe("POST");
    expect(seen[0]!.path).toBe("/api/v1/products/bulk");
    expect(seen[0]!.body).toEqual({ items: [{ name: "a" }, { name: "b" }] });
    expect(result.data).toEqual(rows(2));
  });

  it("updateMany patches {ids, variables}", async () => {
    const seen = fakeFetch(() => json(200, { data: rows(2) }));
    await list.updateMany({
      resource: "products",
      ids: ["u1", 2],
      variables: { active: false },
    });
    expect(seen[0]!.method).toBe("PATCH");
    expect(seen[0]!.path).toBe("/api/v1/products/bulk");
    expect(seen[0]!.body).toEqual({
      ids: ["u1", 2],
      variables: { active: false },
    });
  });

  it("deleteMany deletes {ids}", async () => {
    const seen = fakeFetch(() => json(200, { data: rows(1) }));
    await list.deleteMany({ resource: "products", ids: ["u1"] });
    expect(seen[0]!.method).toBe("DELETE");
    expect(seen[0]!.path).toBe("/api/v1/products/bulk");
    expect(seen[0]!.body).toEqual({ ids: ["u1"] });
  });

  it("splits 1200 items into chunks of 500, in order", async () => {
    const seen = fakeFetch(({ body }) =>
      json(201, { data: (body as { items: unknown[] }).items }),
    );
    const variables = Array.from({ length: 1200 }, (_, i) => ({ n: i }));
    const result = await list.createMany({ resource: "products", variables });
    expect(
      seen.map((s) => (s.body as { items: unknown[] }).items.length),
    ).toEqual([500, 500, 200]);
    expect(result.data).toEqual(variables);
  });

  it("splits updateMany and deleteMany ids the same way", async () => {
    const ids = Array.from({ length: 1001 }, (_, i) => `u${i}`);
    const seen = fakeFetch(() => json(200, { data: [] }));
    await list.updateMany({ resource: "products", ids, variables: { a: 1 } });
    await list.deleteMany({ resource: "products", ids });
    expect(
      seen.map(
        (s) => `${s.method} ${(s.body as { ids: unknown[] }).ids.length}`,
      ),
    ).toEqual([
      "PATCH 500",
      "PATCH 500",
      "PATCH 1",
      "DELETE 500",
      "DELETE 500",
      "DELETE 1",
    ]);
    expect((seen[0]!.body as { variables: unknown }).variables).toEqual({
      a: 1,
    });
  });

  it("names how far it got when a later chunk fails", async () => {
    let n = 0;
    const seen = fakeFetch(() =>
      ++n === 2
        ? apiError(422, "validation failed", { items: ["bad"] })
        : json(201, { data: [] }),
    );
    const variables = Array.from({ length: 1200 }, (_, i) => ({ n: i }));
    const error = await failure(
      list.createMany({ resource: "products", variables }),
    );
    expect(error).toEqual({
      statusCode: 422,
      message: "Stopped after 500 of 1200: validation failed",
      errors: { items: ["bad"] },
    });
    expect(seen).toHaveLength(2);
  });

  it("leaves the message alone when the first chunk fails", async () => {
    fakeFetch(() => apiError(409, "conflict"));
    const error = await failure(
      list.deleteMany({
        resource: "products",
        ids: Array.from({ length: 600 }, (_, i) => `u${i}`),
      }),
    );
    expect(error.message).toBe("conflict");
  });
});

describe("custom", () => {
  it("GETs with query, filters and sorters", async () => {
    const seen = fakeFetch(() => json(200, { data: { total: 3 } }));
    const result = await list.custom!({
      url: "/api/v1/reports/sales",
      method: "get",
      query: { branch: "b1", days: 7, flag: true, skipped: undefined },
      filters: [{ field: "status", operator: "eq", value: "paid" }],
      sorters: [{ field: "day", order: "desc" }],
    });
    expect(seen[0]!.method).toBe("GET");
    expect(seen[0]!.path).toBe("/api/v1/reports/sales");
    expect(Object.fromEntries(seen[0]!.query)).toEqual({
      branch: "b1",
      days: "7",
      flag: "true",
      sort: "-day",
      filters: '[{"field":"status","operator":"eq","value":"paid"}]',
    });
    expect(result).toEqual({ data: { total: 3 } });
  });

  it("POSTs a payload", async () => {
    const seen = fakeFetch(() => json(200, { data: { ok: true } }));
    const result = await list.custom!({
      url: "/api/v1/sales/s1/void",
      method: "post",
      payload: { reason: "mistake" },
    });
    expect(seen[0]!.method).toBe("POST");
    expect(seen[0]!.body).toEqual({ reason: "mistake" });
    expect(result).toEqual({ data: { ok: true } });
  });

  it("does not forward caller headers", async () => {
    const seen = fakeFetch(() => json(200, { data: {} }));
    await list.custom!({
      url: "/api/v1/x",
      method: "get",
      headers: { "X-Evil": "1" },
    });
    expect(seen[0]!.headers.has("X-Evil")).toBe(false);
  });

  it.each(["https://evil.example/api", "//evil.example/api", "api/v1/x"])(
    "refuses %s before any fetch",
    async (url) => {
      const seen = fakeFetch(() => json(200, { data: {} }));
      await expect(list.custom!({ url, method: "get" })).rejects.toThrow(
        "path must start with a single /",
      );
      expect(seen).toHaveLength(0);
    },
  );

  it("refuses a method the API client cannot send", async () => {
    const seen = fakeFetch(() => json(200, { data: {} }));
    const error = await failure(
      list.custom!({ url: "/api/v1/x", method: "head" }),
    );
    expect(error.statusCode).toBe(400);
    expect(seen).toHaveLength(0);
  });
});

describe("getHeaders", () => {
  it("adds its headers to every request, read at call time", async () => {
    let branch = "b1";
    const provider = createDataProvider({
      getHeaders: () => ({ "X-Branch-Id": branch }),
    });
    const seen = fakeFetch(() => json(200, { data: { id: "u1" } }));
    await provider.getOne({ resource: "products", id: "u1" });
    branch = "b2";
    await provider.update({
      resource: "products",
      id: "u1",
      variables: { a: 1 },
    });
    await provider.custom!({ url: "/api/v1/x", method: "get" });
    expect(seen.map((s) => s.headers.get("X-Branch-Id"))).toEqual([
      "b1",
      "b2",
      "b2",
    ]);
  });

  it("cannot override the CSRF token, Content-Type or Accept", async () => {
    setCsrfToken(csrf);
    const provider = createDataProvider({
      getHeaders: () => ({
        "X-CSRF-Token": "forged",
        "x-csrf-token": "forged-lower",
        "content-type": "text/plain",
        Accept: "text/html",
        "X-Branch-Id": "b1",
      }),
    });
    const seen = fakeFetch(() => json(200, { data: {} }));
    await provider.create({ resource: "products", variables: { a: 1 } });
    const headers = seen[0]!.headers;
    expect(headers.get("X-CSRF-Token")).toBe(csrf);
    expect(headers.get("Content-Type")).toBe("application/json");
    expect(headers.get("Accept")).toBe("application/json");
    expect(headers.get("X-Branch-Id")).toBe("b1");
  });
});

describe("errors and CSRF", () => {
  it("passes a 422 through with statusCode, message and errors", async () => {
    fakeFetch(() =>
      apiError(422, "validation failed", { name: ["is required"] }),
    );
    const error = await failure(
      list.create({ resource: "products", variables: {} }),
    );
    expect(error).toEqual({
      statusCode: 422,
      message: "validation failed",
      errors: { name: ["is required"] },
    });
  });

  it("passes a 409 through", async () => {
    fakeFetch(() => apiError(409, "version conflict"));
    const error = await failure(
      list.update({ resource: "products", id: "u1", variables: {} }),
    );
    expect(error).toEqual({ statusCode: 409, message: "version conflict" });
  });

  it("sends the CSRF token on unsafe methods only", async () => {
    setCsrfToken(csrf);
    const seen = fakeFetch(() => json(200, { data: { id: "u1" } }));
    await list.getOne({ resource: "products", id: "u1" });
    await list.create({ resource: "products", variables: {} });
    await list.update({ resource: "products", id: "u1", variables: {} });
    await list.deleteOne({ resource: "products", id: "u1" });
    await list.custom!({ url: "/api/v1/x", method: "put", payload: {} });
    expect(seen.map((s) => s.headers.get("X-CSRF-Token"))).toEqual([
      null,
      csrf,
      csrf,
      csrf,
      csrf,
    ]);
  });
});

describe("cursor provider", () => {
  const cursor = createCursorDataProvider();

  it("asks for the first page with an empty cursor, never page or sort", async () => {
    const seen = fakeFetch(() =>
      json(200, { data: rows(2), next_cursor: "abc" }),
    );
    const result = await cursor.getList({
      resource: "stock-movements",
      pagination: { currentPage: 1, pageSize: 30, mode: "server" },
      sorters: [{ field: "created_at", order: "desc" }],
      filters: [{ field: "kind", operator: "eq", value: "sale" }],
    });
    expect(seen[0]!.path).toBe("/api/v1/stock-movements");
    expect(seen[0]!.query.has("cursor")).toBe(true);
    expect(seen[0]!.query.get("cursor")).toBe("");
    expect(seen[0]!.query.get("per_page")).toBe("30");
    expect(seen[0]!.query.get("filters")).toBe(
      '[{"field":"kind","operator":"eq","value":"sale"}]',
    );
    expect(seen[0]!.query.has("page")).toBe(false);
    expect(seen[0]!.query.has("sort")).toBe(false);
    expect(result).toEqual({
      data: rows(2),
      total: 2,
      cursor: { next: "abc" },
    });
  });

  it("sends the cursor it was given for the next page", async () => {
    const seen = fakeFetch(() =>
      json(200, { data: rows(1), next_cursor: null }),
    );
    // Refine passes the page param, here a cursor, as `currentPage`.
    await cursor.getList({
      resource: "stock-movements",
      pagination: { currentPage: "abc" as unknown as number, pageSize: 30 },
    });
    expect(seen[0]!.query.get("cursor")).toBe("abc");
    expect(seen[0]!.query.has("page")).toBe(false);
    expect(seen[0]!.query.has("sort")).toBe(false);
  });

  it("reports no next page on the last page", async () => {
    fakeFetch(() => json(200, { data: rows(1), next_cursor: null }));
    const result = await cursor.getList({ resource: "audit-logs" });
    expect(result.cursor).toEqual({ next: undefined });
    expect(result.total).toBe(1);
  });

  it("keeps the other methods of the default provider and getHeaders", async () => {
    const withHeaders = createCursorDataProvider({
      getHeaders: () => ({ "X-Branch-Id": "b1" }),
    });
    const seen = fakeFetch(() =>
      json(200, { data: { id: "u1" }, next_cursor: null }),
    );
    await withHeaders.getOne({ resource: "audit-logs", id: "u1" });
    await withHeaders.getList({ resource: "audit-logs" });
    expect(seen.map((s) => s.headers.get("X-Branch-Id"))).toEqual(["b1", "b1"]);
    expect(seen[0]!.path).toBe("/api/v1/audit-logs/u1");
  });
});
