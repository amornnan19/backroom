import {
  Refine,
  useCreate,
  useInfiniteList,
  useList,
  type HttpError,
} from "@refinedev/core";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { apiError, json } from "../test/fake-api";
import { createCursorDataProvider, createDataProvider } from "./data-provider";

// Refine's own hooks against the provider: proves it satisfies the installed
// version's contract, not only the shapes the unit tests expect.

const dataProvider = {
  default: createDataProvider(),
  cursor: createCursorDataProvider(),
};

function mount(children: React.ReactNode) {
  return render(
    <Refine
      dataProvider={dataProvider}
      resources={[{ name: "products" }, { name: "stock-movements" }]}
      options={{ disableTelemetry: true }}
    >
      {children}
    </Refine>,
  );
}

type Seen = { method: string; url: string };

function fakeFetch(reply: (seen: Seen) => Response) {
  const seen: Seen[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const call = { method: init.method ?? "GET", url };
      seen.push(call);
      return reply(call);
    }),
  );
  return seen;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("with Refine's hooks", () => {
  it("useList delivers data and total", async () => {
    fakeFetch(() => json(200, { data: [{ id: "a", name: "Tea" }], total: 41 }));
    function Probe() {
      const { result } = useList({ resource: "products" });
      return (
        <p>
          {result.data.map((r) => r["name"]).join(",")} of {result.total}
        </p>
      );
    }
    mount(<Probe />);
    expect(await screen.findByText("Tea of 41")).toBeInTheDocument();
  });

  it("useCreate surfaces a 422 on mutation.error.errors", async () => {
    fakeFetch(() =>
      apiError(422, "validation failed", { name: ["is required"] }),
    );
    function Probe() {
      const { mutate, mutation } = useCreate();
      const error = mutation.error as HttpError | null;
      return (
        <>
          <button onClick={() => mutate({ resource: "products", values: {} })}>
            save
          </button>
          <p>{error ? JSON.stringify(error.errors) : "no error"}</p>
        </>
      );
    }
    mount(<Probe />);
    fireEvent.click(screen.getByText("save"));
    expect(
      await screen.findByText('{"name":["is required"]}'),
    ).toBeInTheDocument();
  });

  it("useInfiniteList with the cursor provider loads two pages, then has no next page", async () => {
    const seen = fakeFetch(({ url }) => {
      const cursor = new URL(url, "http://x").searchParams.get("cursor");
      return cursor === ""
        ? json(200, { data: [{ id: "a" }, { id: "b" }], next_cursor: "c1" })
        : json(200, { data: [{ id: "c" }], next_cursor: null });
    });
    function Probe() {
      const { result, query } = useInfiniteList({
        resource: "stock-movements",
        dataProviderName: "cursor",
        pagination: { pageSize: 2 },
      });
      const ids = result.data?.pages.flatMap((p) => p.data.map((r) => r.id));
      return (
        <>
          <p>rows: {ids?.join(",")}</p>
          <p>next: {String(result.hasNextPage)}</p>
          <button onClick={() => void query.fetchNextPage()}>more</button>
        </>
      );
    }
    mount(<Probe />);
    expect(await screen.findByText("rows: a,b")).toBeInTheDocument();
    expect(screen.getByText("next: true")).toBeInTheDocument();

    fireEvent.click(screen.getByText("more"));
    expect(await screen.findByText("rows: a,b,c")).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.getByText("next: false")).toBeInTheDocument(),
    );

    expect(seen.map((s) => s.url)).toEqual([
      "/api/v1/stock-movements?cursor=&per_page=2",
      "/api/v1/stock-movements?cursor=c1&per_page=2",
    ]);
  });

  // Refine passes the query's abort signal in `meta`, the provider hands it
  // to fetch, and TanStack drops the AbortError of a request it cancelled: no
  // error reaches the notification provider or the screen.
  it("cancels a superseded list request without reporting an error", async () => {
    const signals: AbortSignal[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        const page = new URL(url, "http://x").searchParams.get("page");
        if (page === "1") {
          signals.push(init.signal!);
          // Never answers; ends only when it is aborted.
          return new Promise<Response>((_resolve, reject) => {
            init.signal!.addEventListener("abort", () =>
              reject(new DOMException("aborted", "AbortError")),
            );
          });
        }
        return json(200, { data: [{ id: "b", name: "Page two" }], total: 2 });
      }),
    );
    const open = vi.fn();
    function Probe() {
      const [page, setPage] = useState(1);
      const { result, query } = useList({
        resource: "products",
        pagination: { currentPage: page, pageSize: 1 },
      });
      return (
        <>
          <button onClick={() => setPage(2)}>next</button>
          <p>{result.data?.map((r) => r["name"]).join(",")}</p>
          <p>{query.isError ? "failed" : "ok"}</p>
        </>
      );
    }
    render(
      <Refine
        dataProvider={dataProvider}
        notificationProvider={{ open, close: vi.fn() }}
        resources={[{ name: "products" }]}
        options={{ disableTelemetry: true }}
      >
        <Probe />
      </Refine>,
    );
    await waitFor(() => expect(signals).toHaveLength(1));

    fireEvent.click(screen.getByText("next"));

    expect(await screen.findByText("Page two")).toBeInTheDocument();
    expect(signals[0]!.aborted).toBe(true);
    expect(screen.getByText("ok")).toBeInTheDocument();
    expect(open).not.toHaveBeenCalled();
  });
});
