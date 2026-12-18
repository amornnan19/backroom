import type {
  BaseKey,
  BaseRecord,
  CrudFilter,
  CrudSort,
  DataProvider,
  HttpError,
  MetaQuery,
} from "@refinedev/core";
import { request } from "../api/http";
import type {
  CursorListEnvelope,
  ItemEnvelope,
  ListEnvelope,
  ManyEnvelope,
} from "../api";

// Refine's data provider for the API's conventions (docs/spec.md 5.1 to 5.4,
// apps/api/README.md "Lists"). Everything goes through `request`.

export type DataProviderOptions = {
  apiUrl?: string;
  // Added to every request, for example `X-Branch-Id`. It cannot override the
  // headers `request` sets itself.
  getHeaders?: () => Record<string, string>;
};

const defaultApiUrl = "/api/v1";
const defaultPerPage = 20;
const maxPerPage = 100;
const maxSorters = 3;
const maxFiltersBytes = 8192;
const maxAllRows = 1000;
const manyChunk = 100;
const bulkChunk = 500;

type Query = Record<string, string | number | boolean | undefined>;

function fail(message: string, statusCode = 400): HttpError {
  return { statusCode, message };
}

// The API has no "everything" mode, so a request for one is a request to read
// pages until the rows run out (see `getList`).
function pagingOff(mode: string | undefined) {
  return mode === "off" || mode === "client";
}

function sortParam(sorters: CrudSort[] | undefined): string | undefined {
  if (!sorters || sorters.length === 0) {
    return undefined;
  }
  return sorters
    .slice(0, maxSorters)
    .map(({ field, order }) => (order === "desc" ? `-${field}` : field))
    .join(",");
}

function filtersParam(filters: CrudFilter[] | undefined): string | undefined {
  if (!filters || filters.length === 0) {
    return undefined;
  }
  const json = JSON.stringify(filters);
  if (new TextEncoder().encode(json).length > maxFiltersBytes) {
    throw fail("Too many filter conditions.");
  }
  return json;
}

function chunks<T>(items: T[], size: number): T[][] {
  const out: T[][] = [];
  for (let i = 0; i < items.length; i += size) {
    out.push(items.slice(i, i + size));
  }
  return out;
}

// The abort signal Refine hands a query: `useList`, `useOne` and `useMany`
// put the query context's `signal` into `meta` (`prepareQueryContext` in
// @refinedev/core). TanStack aborts it when the query is superseded or has no
// observer left, so passing it on cancels the request itself. Mutations get no
// signal, and a write is never aborted.
function signalOf(meta?: MetaQuery): AbortSignal | undefined {
  const signal: unknown = meta?.["signal"];
  return typeof signal === "object" && signal !== null && "aborted" in signal
    ? (signal as AbortSignal)
    : undefined;
}

// An id becomes one path segment. `.` and `..` would be resolved by the
// browser (and by a proxy) into another path, and a slash or backslash would
// start a new segment, so none of them is sent.
function checkId(id: BaseKey): string {
  const value = String(id);
  if (value === "." || value === ".." || /[/\\]/.test(value)) {
    throw fail("Invalid id.");
  }
  return value;
}

function resourcePath(resource: string, meta?: MetaQuery): string {
  const path = meta?.path;
  if (path === undefined) {
    return `/${resource}`;
  }
  if (typeof path !== "string" || !/^\/(?![/\\])/.test(path)) {
    throw fail("meta.path must start with a single /");
  }
  return path;
}

export function createDataProvider({
  apiUrl = defaultApiUrl,
  getHeaders,
}: DataProviderOptions = {}): Required<DataProvider> {
  const base = apiUrl.replace(/\/+$/, "");

  function call<T>(
    method: Parameters<typeof request>[0],
    path: string,
    options: { body?: unknown; query?: Query; signal?: AbortSignal } = {},
  ) {
    const headers = getHeaders?.();
    return request<T>(method, `${base}${path}`, {
      ...options,
      ...(headers ? { headers } : {}),
    });
  }

  function itemPath(resource: string, id: BaseKey, meta?: MetaQuery): string {
    return `${resourcePath(resource, meta)}/${encodeURIComponent(checkId(id))}`;
  }

  // Runs the chunks in sequence. When one fails after others were applied, the
  // caller is told how far it got.
  async function inChunks<T>(
    items: T[],
    size: number,
    send: (chunk: T[]) => Promise<BaseRecord[]>,
  ): Promise<BaseRecord[]> {
    const rows: BaseRecord[] = [];
    let done = 0;
    for (const chunk of chunks(items, size)) {
      try {
        rows.push(...(await send(chunk)));
      } catch (error) {
        if (done > 0 && typeof error === "object" && error !== null) {
          const failed = error as HttpError;
          throw {
            ...failed,
            message: `Stopped after ${done} of ${items.length}: ${failed.message}`,
          } satisfies HttpError;
        }
        throw error;
      }
      done += chunk.length;
    }
    return rows;
  }

  const provider: Required<DataProvider> = {
    getApiUrl: () => base,

    async getList({ resource, pagination, sorters, filters, meta }) {
      const path = resourcePath(resource, meta);
      const filtersJson = filtersParam(filters);
      const sort = sortParam(sorters);
      const signal = signalOf(meta);

      if (pagingOff(pagination?.mode)) {
        const rows: BaseRecord[] = [];
        for (let page = 1; ; page++) {
          const body = await call<ListEnvelope>("GET", path, {
            query: {
              page,
              per_page: maxPerPage,
              sort,
              filters: filtersJson,
            },
            ...(signal ? { signal } : {}),
          });
          if (body.total > maxAllRows) {
            throw fail(`Too many rows to load at once (limit ${maxAllRows}).`);
          }
          rows.push(...body.data);
          if (body.data.length === 0 || rows.length >= body.total) {
            return { data: rows as never, total: body.total };
          }
        }
      }

      const body = await call<ListEnvelope>("GET", path, {
        query: {
          page: pagination?.currentPage ?? 1,
          per_page: pagination?.pageSize ?? defaultPerPage,
          sort,
          filters: filtersJson,
        },
        ...(signal ? { signal } : {}),
      });
      return { data: body.data as never, total: body.total };
    },

    async getOne({ resource, id, meta }) {
      const signal = signalOf(meta);
      const body = await call<ItemEnvelope>(
        "GET",
        itemPath(resource, id, meta),
        signal ? { signal } : {},
      );
      return { data: body.data as never };
    },

    async getMany({ resource, ids, meta }) {
      const path = resourcePath(resource, meta);
      const unique = [...new Set(ids.map(String))];
      const signal = signalOf(meta);
      const rows = await inChunks(unique, manyChunk, async (chunk) => {
        const body = await call<ManyEnvelope>("GET", path, {
          query: { ids: chunk.join(",") },
          ...(signal ? { signal } : {}),
        });
        return body.data;
      });
      return { data: rows as never };
    },

    async create({ resource, variables, meta }) {
      const body = await call<ItemEnvelope>(
        "POST",
        resourcePath(resource, meta),
        { body: variables },
      );
      return { data: body.data as never };
    },

    async update({ resource, id, variables, meta }) {
      const body = await call<ItemEnvelope>(
        "PATCH",
        itemPath(resource, id, meta),
        { body: variables },
      );
      return { data: body.data as never };
    },

    async deleteOne({ resource, id, variables, meta }) {
      const body = await call<ItemEnvelope>(
        "DELETE",
        itemPath(resource, id, meta),
        variables === undefined ? {} : { body: variables },
      );
      return { data: body.data as never };
    },

    async createMany({ resource, variables, meta }) {
      const path = `${resourcePath(resource, meta)}/bulk`;
      const rows = await inChunks(variables, bulkChunk, async (items) => {
        const body = await call<ManyEnvelope>("POST", path, {
          body: { items },
        });
        return body.data;
      });
      return { data: rows as never };
    },

    async updateMany({ resource, ids, variables, meta }) {
      const path = `${resourcePath(resource, meta)}/bulk`;
      const rows = await inChunks(ids, bulkChunk, async (chunk) => {
        const body = await call<ManyEnvelope>("PATCH", path, {
          body: { ids: chunk, variables },
        });
        return body.data;
      });
      return { data: rows as never };
    },

    async deleteMany({ resource, ids, meta }) {
      const path = `${resourcePath(resource, meta)}/bulk`;
      const rows = await inChunks(ids, bulkChunk, async (chunk) => {
        const body = await call<ManyEnvelope>("DELETE", path, {
          body: { ids: chunk },
        });
        return body.data;
      });
      return { data: rows as never };
    },

    // Caller headers are not forwarded; `getHeaders` is the one way to add some.
    async custom({ url, method, payload, query, filters, sorters, meta }) {
      const signal = signalOf(meta);
      const verb = method.toUpperCase();
      if (!["GET", "POST", "PUT", "PATCH", "DELETE"].includes(verb)) {
        throw fail(`Unsupported method ${method}.`);
      }
      const params: Query = {};
      if (query && typeof query === "object") {
        for (const [key, value] of Object.entries(query)) {
          if (value === undefined) {
            continue;
          }
          params[key] =
            typeof value === "string" ||
            typeof value === "number" ||
            typeof value === "boolean"
              ? value
              : JSON.stringify(value);
        }
      }
      const sort = sortParam(sorters);
      if (sort !== undefined) {
        params["sort"] = sort;
      }
      const filtersJson = filtersParam(filters);
      if (filtersJson !== undefined) {
        params["filters"] = filtersJson;
      }
      // `url` is used as given: `request` refuses anything that is not a path
      // on this origin, before any fetch.
      const body = await request<{ data?: unknown } | undefined>(
        verb as Parameters<typeof request>[0],
        url,
        {
          query: params,
          ...(payload !== undefined ? { body: payload } : {}),
          ...(getHeaders ? { headers: getHeaders() } : {}),
          ...(signal ? { signal } : {}),
        },
      );
      return { data: (body?.data ?? body) as never };
    },
  };
  return provider;
}

// For ledgers (stock movements, audit logs) that page by cursor. Refine's
// `useInfiniteList` reads `cursor.next` from the response of `getList` and
// passes it back as `pagination.currentPage` (the first page is the numeric
// `currentPage`, 1 by default), so a string there is a cursor and a number is
// the first page. The API's first page is an empty `cursor`, which must be
// present: without `cursor` the request is a page-mode request.
export function createCursorDataProvider(
  options: DataProviderOptions = {},
): Required<DataProvider> {
  const provider = createDataProvider(options);
  const { apiUrl = defaultApiUrl, getHeaders } = options;
  const base = apiUrl.replace(/\/+$/, "");

  return {
    ...provider,
    async getList({ resource, pagination, filters, meta }) {
      const page: unknown = pagination?.currentPage;
      const path = resourcePath(resource, meta);
      const signal = signalOf(meta);
      const body = await request<CursorListEnvelope>("GET", `${base}${path}`, {
        query: {
          cursor: typeof page === "string" ? page : "",
          per_page: pagination?.pageSize ?? defaultPerPage,
          filters: filtersParam(filters),
        },
        ...(getHeaders ? { headers: getHeaders() } : {}),
        ...(signal ? { signal } : {}),
      });
      return {
        data: body.data as never,
        total: body.data.length,
        cursor: { next: body.next_cursor ?? undefined },
      };
    },
  };
}
