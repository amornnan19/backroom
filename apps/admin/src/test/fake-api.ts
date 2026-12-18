import { vi } from "vitest";
import type { Category, CategoryNode, Me, Supplier } from "../api";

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

// The suppliers the fake API starts with: the first is used by a purchase
// order, so deleting it is a 409 `record is in use`, as in the real API.
export const usedSupplierId = "0194a8f0-0000-7000-8000-0000000000a1";

export function seedSuppliers(): Supplier[] {
  const row = (
    n: number,
    name: string,
    phone: string | null,
    email: string | null,
  ): Supplier => ({
    id: `0194a8f0-0000-7000-8000-0000000000a${n}`,
    name,
    phone,
    email,
    version: 1,
    created_at: `2026-12-0${n}T08:00:00Z`,
    updated_at: `2026-12-1${n}T07:05:00Z`,
  });
  return [
    row(1, "Example Textiles Co.", "000-000-0001", "sales@textiles.test"),
    row(2, "Sample Accessories Ltd.", null, "orders@accessories.test"),
    row(3, "Baan Suan Textiles", "000-000-0003", null),
    row(4, "Siam Paper Supply", null, null),
  ];
}

// The categories the fake API starts with, as the real seed lays them out
// (positions are among siblings):
//
//   Clothing [0] (no products)
//     Tops [0] (1 product)
//       T-Shirts [0] (3 products)
//     Bottoms [1] (1 product)
//   Accessories [1] (no products)
//     Bags [0] (1 product)
//     Hats [1] (no products: the one that can be deleted)
export const cat = {
  clothing: "0194a8f0-0000-7000-8000-0000000000c1",
  tops: "0194a8f0-0000-7000-8000-0000000000c2",
  tshirts: "0194a8f0-0000-7000-8000-0000000000c3",
  bottoms: "0194a8f0-0000-7000-8000-0000000000c4",
  accessories: "0194a8f0-0000-7000-8000-0000000000c5",
  bags: "0194a8f0-0000-7000-8000-0000000000c6",
  hats: "0194a8f0-0000-7000-8000-0000000000c7",
  missing: "0194a8f0-0000-7000-8000-0000000000cf",
};

export function seedCategories(): Category[] {
  const row = (
    id: string,
    name: string,
    parent: string | null,
    position: number,
  ): Category => ({
    id,
    name,
    parent_id: parent,
    position,
    version: 1,
    created_at: "2026-12-01T08:00:00Z",
    updated_at: "2026-12-01T08:00:00Z",
  });
  return [
    row(cat.clothing, "Clothing", null, 0),
    row(cat.tops, "Tops", cat.clothing, 0),
    row(cat.tshirts, "T-Shirts", cat.tops, 0),
    row(cat.bottoms, "Bottoms", cat.clothing, 1),
    row(cat.accessories, "Accessories", null, 1),
    row(cat.bags, "Bags", cat.accessories, 0),
    row(cat.hats, "Hats", cat.accessories, 1),
  ];
}

export function seedProductCounts(): Record<string, number> {
  return {
    [cat.tops]: 1,
    [cat.tshirts]: 3,
    [cat.bottoms]: 1,
    [cat.bags]: 1,
  };
}

// The API's validation of a supplier body (apps/api/internal/suppliers):
// trimmed values, at most 200, 50 and 254 characters, no control character, a
// phone of digits, spaces and + - ( ) with at least one digit, an email with
// one @ and no white space (stored lower-cased), and a blank phone or email
// stored as null. `only` limits the check to the fields the body carries
// (PATCH); `name` is never null.
// eslint-disable-next-line no-control-regex
const controlCharacter = /[\u0000-\u001f\u007f]/;

function checkSupplierBody(
  body: Record<string, unknown>,
  partial: boolean,
): { errors: Record<string, string[]>; values: Partial<Supplier> } {
  const errors: Record<string, string[]> = {};
  const values: Partial<Supplier> = {};
  const add = (field: string, message: string) =>
    (errors[field] = [...(errors[field] ?? []), message]);

  if (!partial || "name" in body) {
    const raw = body["name"];
    const name = typeof raw === "string" ? raw.trim() : "";
    if (controlCharacter.test(name)) {
      add("name", "contains an invalid character");
    } else if (name === "") {
      add("name", "is required");
    } else if ([...name].length > 200) {
      add("name", "must be at most 200 characters");
    } else {
      values.name = name;
    }
  }
  for (const field of ["phone", "email"] as const) {
    if (partial && !(field in body)) {
      continue;
    }
    const raw = body[field];
    const value = typeof raw === "string" ? raw.trim() : "";
    if (value === "") {
      values[field] = null;
    } else if (controlCharacter.test(value)) {
      add(field, "contains an invalid character");
    } else if (field === "phone") {
      if ([...value].length > 50) {
        add(field, "must be at most 50 characters");
      }
      if (!/^[0-9 +\-()]+$/.test(value) || !/[0-9]/.test(value)) {
        add(field, "must be a phone number");
      }
      values.phone = value;
    } else {
      const email = value.toLowerCase();
      if (!/^[^@\s]+@[^@\s]+$/.test(email) || [...email].length > 254) {
        add(field, "must be a valid email address");
      }
      values.email = email;
    }
  }
  return { errors, values };
}

export function installFakeApi({ signedIn = false } = {}) {
  const state = {
    signedIn,
    name: user.name,
    locale: user.locale,
    suppliers: seedSuppliers(),
    categories: seedCategories(),
    productCounts: seedProductCounts(),
  };
  const calls: Call[] = [];
  const overrides = new Map<string, Handler>();
  const holds = new Map<string, Promise<void>>();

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

  // The suppliers endpoints as the API serves them (apps/api/internal/suppliers):
  // page mode with `contains` on name and the sortable fields, `ids`, the
  // version check and the in-use refusal.
  const suppliersApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/suppliers(?:\/([^/]+))?$/.exec(url.pathname);
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const id = match[1];
    const found = state.suppliers.find((row) => row.id === id);
    const now = new Date().toISOString();

    if (id === undefined && call.method === "GET") {
      const ids = url.searchParams.get("ids");
      if (ids !== null) {
        const wanted = ids.split(",");
        return json(200, {
          data: state.suppliers.filter((row) => wanted.includes(row.id)),
        });
      }
      let rows = [...state.suppliers];
      const filters = JSON.parse(url.searchParams.get("filters") ?? "[]") as {
        field: string;
        operator: string;
        value: string;
      }[];
      for (const filter of filters) {
        if (filter.field !== "name" || filter.operator !== "contains") {
          return apiError(422, "Validation failed", {
            filters: ["unknown field"],
          });
        }
        rows = rows.filter((row) =>
          row.name.toLowerCase().includes(filter.value.toLowerCase()),
        );
      }
      const sorts = (url.searchParams.get("sort") ?? "name").split(",");
      // Only these are sortable; `phone` is filterable but not sortable.
      const sortable = ["name", "email", "created_at", "updated_at"];
      if (sorts.some((sort) => !sortable.includes(sort.replace(/^-/, "")))) {
        return apiError(422, "Validation failed", { sort: ["unknown field"] });
      }
      rows.sort((a, b) => {
        for (const sort of sorts) {
          const desc = sort.startsWith("-");
          const key = (desc ? sort.slice(1) : sort) as
            "name" | "email" | "updated_at" | "created_at";
          const result = (a[key] ?? "").localeCompare(b[key] ?? "");
          if (result !== 0) {
            return desc ? -result : result;
          }
        }
        return a.id.localeCompare(b.id);
      });
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json(200, {
        data: rows.slice((page - 1) * perPage, page * perPage),
        total: rows.length,
      });
    }

    if (id === undefined && call.method === "POST") {
      const { errors, values } = checkSupplierBody(
        (call.body ?? {}) as Record<string, unknown>,
        false,
      );
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const row: Supplier = {
        id: `0194a8f0-0000-7000-8000-0000000000${(state.suppliers.length + 10).toString(16)}`,
        name: values.name!,
        phone: values.phone ?? null,
        email: values.email ?? null,
        version: 1,
        created_at: now,
        updated_at: now,
      };
      state.suppliers.push(row);
      return json(201, { data: row });
    }

    if (id !== undefined && call.method === "GET") {
      return found ? json(200, { data: found }) : apiError(404, "not found");
    }

    if (id !== undefined && call.method === "PATCH") {
      // As the API: the body is validated before the version and the
      // existence are looked at.
      const body = (call.body ?? {}) as Record<string, unknown>;
      const { errors, values } = checkSupplierBody(body, true);
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      Object.assign(found, values);
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: found });
    }

    if (id !== undefined && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.id === usedSupplierId) {
        return apiError(409, "record is in use");
      }
      state.suppliers = state.suppliers.filter((row) => row.id !== id);
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
  };

  // The categories endpoints as the API serves them
  // (apps/api/internal/categories): the nested tree with product counts, create
  // under a parent at most 3 levels deep, a versioned rename that takes the
  // name only, a versioned move that numbers both sibling lists from 0 again
  // and refuses a cycle or a fifth level, and a delete that refuses a category
  // with subcategories or products.
  const categoriesApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/categories(?:\/([^/]+))?(?:\/(move))?$/.exec(
      url.pathname,
    );
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const [, segment, action] = match;
    const rows = state.categories;
    const now = new Date().toISOString();
    const body = (call.body ?? {}) as Record<string, unknown>;
    const siblings = (parent: string | null) =>
      rows
        .filter((row) => row.parent_id === parent)
        .sort(
          (a, b) => a.position - b.position || a.name.localeCompare(b.name),
        );
    const renumber = (parent: string | null) =>
      siblings(parent).forEach((row, i) => (row.position = i));
    // 1 for a root.
    const depth = (id: string | null): number => {
      let n = 0;
      for (
        let row = rows.find((r) => r.id === id);
        row;
        row = rows.find((r) => r.id === row!.parent_id)
      ) {
        n += 1;
      }
      return n;
    };
    const height = (id: string): number =>
      1 +
      Math.max(
        0,
        ...rows.filter((r) => r.parent_id === id).map((r) => height(r.id)),
      );
    const under = (id: string, ancestor: string): boolean => {
      for (
        let row = rows.find((r) => r.id === id);
        row;
        row = rows.find((r) => r.id === row!.parent_id)
      ) {
        if (row.id === ancestor) {
          return true;
        }
      }
      return false;
    };
    const unknown = (allowed: string[]) =>
      Object.keys(body).some((key) => !allowed.includes(key));
    const uuid =
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
    const checkName = (raw: unknown, errors: Record<string, string[]>) => {
      const name = typeof raw === "string" ? raw.trim() : "";
      if (controlCharacter.test(name)) {
        errors["name"] = ["contains an invalid character"];
      } else if (name === "") {
        errors["name"] = ["is required"];
      } else if ([...name].length > 100) {
        errors["name"] = ["must be at most 100 characters"];
      }
      return name;
    };

    if (segment === "tree" && call.method === "GET") {
      const build = (parent: string | null): CategoryNode[] =>
        siblings(parent).map((row) => ({
          id: row.id,
          name: row.name,
          parent_id: row.parent_id,
          position: row.position,
          version: row.version,
          product_count: state.productCounts[row.id] ?? 0,
          children: build(row.id),
        }));
      return json(200, { data: build(null) });
    }

    if (segment === undefined && call.method === "POST") {
      if (unknown(["name", "parent_id"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      const name = checkName(body["name"], errors);
      const rawParent = body["parent_id"] ?? null;
      const parent = typeof rawParent === "string" ? rawParent : null;
      if (rawParent !== null && (parent === null || !uuid.test(parent))) {
        errors["parent_id"] = ["must be a valid id"];
      } else if (parent !== null && !rows.some((r) => r.id === parent)) {
        errors["parent_id"] = ["does not exist"];
      } else if (parent !== null && depth(parent) >= 4) {
        errors["parent_id"] = ["would nest categories more than 4 levels deep"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const row: Category = {
        id: `0194a8f0-0000-7000-8000-0000000000d${rows.length.toString(16)}`,
        name,
        parent_id: parent,
        position: siblings(parent).length,
        version: 1,
        created_at: now,
        updated_at: now,
      };
      rows.push(row);
      return json(201, { data: row });
    }

    const found = rows.find((row) => row.id === segment);

    if (segment !== undefined && !action && call.method === "GET") {
      return found ? json(200, { data: found }) : apiError(404, "not found");
    }

    if (segment !== undefined && !action && call.method === "PATCH") {
      if (unknown(["name", "version"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      const name = checkName(body["name"], errors);
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      found.name = name;
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: found });
    }

    if (segment !== undefined && action === "move" && call.method === "POST") {
      if (unknown(["parent_id", "position", "version"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      if (!("parent_id" in body)) {
        errors["parent_id"] = ["is required"];
      }
      const position = body["position"];
      if (typeof position !== "number" || !Number.isInteger(position)) {
        errors["position"] = ["is required"];
      } else if (position < 0) {
        errors["position"] = ["must be 0 or more"];
      }
      const parent = (body["parent_id"] ?? null) as string | null;
      if (
        parent !== null &&
        (typeof parent !== "string" || !uuid.test(parent))
      ) {
        errors["parent_id"] = ["must be a valid id"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (parent !== null) {
        if (!rows.some((r) => r.id === parent)) {
          return apiError(422, "Validation failed", {
            parent_id: ["does not exist"],
          });
        }
        if (under(parent, found.id)) {
          return apiError(422, "Validation failed", {
            parent_id: [
              "cannot be the category itself or one of its descendants",
            ],
          });
        }
        if (depth(parent) + height(found.id) > 4) {
          return apiError(422, "Validation failed", {
            parent_id: ["would nest categories more than 4 levels deep"],
          });
        }
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      const before = found.parent_id;
      const rest = siblings(parent).filter((row) => row.id !== found.id);
      rest.splice(Math.min(position as number, rest.length), 0, found);
      found.parent_id = parent;
      found.version += 1;
      found.updated_at = now;
      rest.forEach((row, i) => (row.position = i));
      if (before !== parent) {
        renumber(before);
      }
      return json(200, { data: found });
    }

    if (segment !== undefined && !action && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (
        rows.some((row) => row.parent_id === found.id) ||
        (state.productCounts[found.id] ?? 0) > 0
      ) {
        return apiError(409, "record is in use");
      }
      rows.splice(rows.indexOf(found), 1);
      renumber(found.parent_id);
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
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
    // A request held by `hold` waits here, after it was recorded, until it is
    // released.
    await (holds.get(key) ?? holds.get(`${method} ${input.split("?")[0]}`));
    // An override may name the path with or without the query string.
    const handler =
      overrides.get(key) ??
      overrides.get(`${method} ${input.split("?")[0]}`) ??
      routes[key];
    if (handler) {
      return handler(call);
    }
    return (
      suppliersApi(call) ?? categoriesApi(call) ?? apiError(404, "not found")
    );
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
    // Puts the fake's own answer back.
    off(key: string) {
      overrides.delete(key);
    },
    // Keeps the answer to one route back, so a test can look at the screen
    // while the request is on its way. Returns the function that lets it go.
    hold(key: string) {
      let release!: () => void;
      holds.set(key, new Promise<void>((resolve) => (release = resolve)));
      return () => {
        holds.delete(key);
        release();
      };
    },
    called(key: string) {
      return calls.filter((call) => `${call.method} ${call.path}` === key);
    },
  };
}
