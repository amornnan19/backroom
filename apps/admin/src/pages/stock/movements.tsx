import { useInfiniteList, useList, type CrudFilter } from "@refinedev/core";
import {
  Alert,
  Button,
  Card,
  Empty,
  Grid,
  Input,
  Select,
  Spin,
  Table,
  Tag,
  Typography,
} from "antd";
import dayjs from "dayjs";
import { useEffect, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import type { StockLevel, StockMovement } from "../../api";
import { failureMessage, isRequestError } from "../../api/errors";
import type { RequestError } from "../../api/http";
import { Icon, searchPath } from "../../icons";
import { StockHeader } from "./header";

// The ledger of the branch in the URL, newest first, read a page at a time by
// cursor (`createCursorDataProvider`, selected with `dataProviderName:
// "cursor"`). The pages load as the user scrolls to the end, and under the list
// there is a button for the same. Filters live in the URL: `q` (text), `reason`
// (repeated) and `variant` (an id, from a level's History link).

const searchDelayMs = 300;
const pageSize = 20;
// The next page is asked for when the end of the list is this near.
const nearPx = 200;
const dash = "—";

const reasonOptions = [
  { value: "purchase", label: "Purchase" },
  { value: "sale", label: "Sale" },
  { value: "return", label: "Return" },
  { value: "adjustment", label: "Adjustment" },
  { value: "transfer", label: "Transfer" },
];
const reasonLabels = new Map(reasonOptions.map((o) => [o.value, o.label]));

const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function formatDate(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

// The sign and a word, so the direction does not rest on colour.
function Change({ delta }: { delta: number }) {
  const added = delta > 0;
  return (
    <span
      className="backroom-num backroom-nowrap"
      style={{ color: added ? "#389e0d" : "#cf1322" }}
    >
      {added ? `+${delta} added` : `−${Math.abs(delta)} removed`}
    </span>
  );
}

// At most two lines of the note, all of it in `title`.
function Note({ note }: { note: string | null }) {
  if (note === null || note === "") {
    return <span>{dash}</span>;
  }
  return (
    <span
      title={note}
      style={{
        display: "-webkit-box",
        WebkitLineClamp: 2,
        WebkitBoxOrient: "vertical",
        overflow: "hidden",
        overflowWrap: "anywhere",
      }}
    >
      {note}
    </span>
  );
}

export function StockMovementsPage() {
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  const [params, setParams] = useSearchParams();

  const search = params.get("q") ?? "";
  const reasons = params
    .getAll("reason")
    .filter((reason) => reasonLabels.has(reason));
  const rawVariant = params.get("variant") ?? "";
  const variant = uuid.test(rawVariant) ? rawVariant : "";

  function change(edit: (next: URLSearchParams) => void) {
    const next = new URLSearchParams(params);
    edit(next);
    setParams(next, { replace: true });
  }

  const filters: CrudFilter[] = [];
  if (search.trim() !== "") {
    const text = search.trim();
    filters.push({
      operator: "or",
      value: ["variant.sku", "product.name"].map((field) => ({
        field,
        operator: "contains" as const,
        value: text,
      })),
    });
  }
  if (reasons.length > 0) {
    filters.push({ field: "reason", operator: "in", value: reasons });
  }
  if (variant !== "") {
    filters.push({ field: "variant.id", operator: "eq", value: variant });
  }

  // Pages are not kept once the view is left (`gcTime`), so coming back starts
  // from the first page, and they are never read again on their own
  // (`staleTime`): a movement written elsewhere does not reshuffle the rows on
  // screen, it shows when the view is opened afresh. That is also why an
  // adjustment on the Levels view does not invalidate this query: there is
  // nothing cached to invalidate while the view is not open.
  const { query, result } = useInfiniteList<StockMovement, RequestError>({
    resource: "stock-movements",
    dataProviderName: "cursor",
    pagination: { pageSize },
    filters,
    queryOptions: { retry: false, staleTime: Infinity, gcTime: 0 },
    errorNotification: false,
  });
  const rows = (result.data?.pages ?? []).flatMap((page) => page.data);
  const hasMore = result.hasNextPage === true;
  const failure = query.error;
  const showFailure = failure !== null && failure.statusCode !== 401;
  const settled = query.isSuccess || (showFailure && rows.length > 0);
  const filtered = search.trim() !== "" || reasons.length > 0 || variant !== "";

  // What the observer and the button do, as of the last render.
  const latest = useRef({ busy: false, load: () => {} });
  const busy = query.isFetching || query.isPlaceholderData;
  useEffect(() => {
    latest.current = {
      busy,
      load: () => void query.fetchNextPage(),
    };
  });
  function loadMore() {
    // One request at a time: asking again while one is on its way would
    // cancel it and start over.
    if (!latest.current.busy) {
      latest.current.load();
    }
  }

  // Loads the next page when the end of the list comes near. An observer only
  // reports a change, so it is made again after each page: the end may still
  // be in view. A failed page is not retried from here.
  const sentinel = useRef<HTMLDivElement>(null);
  const watching = hasMore && !showFailure;
  useEffect(() => {
    const target = sentinel.current;
    if (!watching || !target || typeof IntersectionObserver === "undefined") {
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) {
          loadMore();
        }
      },
      { rootMargin: `0px 0px ${nearPx}px 0px` },
    );
    observer.observe(target);
    return () => observer.disconnect();
  }, [watching, rows.length]);

  // The text box: typing is applied once the user has stopped for a moment
  // (Enter applies at once); the URL fills it when it changes while the user
  // is not typing.
  const [text, setText] = useState(search);
  const [typing, setTyping] = useState(false);
  const [seen, setSeen] = useState(search);
  if (search !== seen) {
    setSeen(search);
    if (!typing) {
      setText(search);
    }
  }
  const searchTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(searchTimer.current), []);

  function submitSearch(value: string) {
    clearTimeout(searchTimer.current);
    setTyping(false);
    change((next) => {
      if (value.trim() === "") {
        next.delete("q");
      } else {
        next.set("q", value);
      }
    });
  }

  function typeSearch(value: string) {
    setText(value);
    setTyping(true);
    clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(() => submitSearch(value), searchDelayMs);
  }

  function clearAll() {
    clearTimeout(searchTimer.current);
    setTyping(false);
    setText("");
    setParams(new URLSearchParams(), { replace: true });
  }

  // The SKU the variant tag names: read from a row of that variant; when no
  // loaded row gives it (a search leaves none), one request for the variant's
  // level in this branch. A variant with no level here is `unknown`.
  const fromRow = rows.find((row) => row.variant.id === variant)?.variant.sku;
  const lookup = useList<StockLevel, RequestError>({
    resource: "stock-levels",
    pagination: { currentPage: 1, pageSize: 1 },
    filters: [{ field: "variant.id", operator: "eq", value: variant }],
    queryOptions: {
      enabled: variant !== "" && settled && fromRow === undefined,
      retry: false,
    },
    errorNotification: false,
  });
  const fromLevel = lookup.result.data?.[0]?.variant.sku;
  const variantSku =
    fromRow ??
    fromLevel ??
    (lookup.query.isSuccess || lookup.query.isError ? "unknown" : dash);

  const empty =
    settled && rows.length === 0 ? (
      <Empty
        image={Empty.PRESENTED_IMAGE_SIMPLE}
        description={
          filtered
            ? "No movements match your search."
            : "No stock movements in this branch yet."
        }
      >
        {filtered ? (
          <Button type="link" onClick={clearAll}>
            Clear search and filters
          </Button>
        ) : null}
      </Empty>
    ) : null;

  const failureAlert = showFailure ? (
    <Alert
      type="error"
      showIcon
      message={
        isRequestError(failure)
          ? failureMessage(failure, "Could not load stock movements.")
          : "Could not load stock movements."
      }
      action={
        <Button
          size="small"
          className={phone ? "backroom-touch" : ""}
          loading={query.isFetching}
          onClick={() =>
            void (rows.length > 0 ? query.fetchNextPage() : query.refetch())
          }
        >
          Retry
        </Button>
      }
      style={{ marginTop: 16, textAlign: "left" }}
    />
  ) : null;

  return (
    <div>
      <StockHeader view="movements" />
      <div
        style={{
          margin: "16px 0",
          display: "flex",
          flexWrap: "wrap",
          gap: 8,
          alignItems: "center",
        }}
      >
        <Input
          allowClear
          placeholder="Search by SKU or product"
          aria-label="Search by SKU or product"
          prefix={<Icon path={searchPath} />}
          style={{ maxWidth: 360 }}
          value={text}
          onChange={(event) => {
            if (event.target.value === "") {
              // The clear icon, or the box emptied.
              clearTimeout(searchTimer.current);
              setText("");
              submitSearch("");
              return;
            }
            typeSearch(event.target.value);
          }}
          onPressEnter={() => submitSearch(text)}
        />
        <Select
          mode="multiple"
          allowClear
          aria-label="Reason"
          placeholder="Reason"
          style={{ minWidth: 200 }}
          options={reasonOptions}
          value={reasons}
          onChange={(values: string[]) =>
            change((next) => {
              next.delete("reason");
              values.forEach((value) => next.append("reason", value));
            })
          }
        />
        {variant !== "" ? (
          <Tag
            closable
            closeIcon={
              <button
                type="button"
                aria-label="Remove the variant filter"
                style={{
                  all: "unset",
                  cursor: "pointer",
                  display: "inline-flex",
                  alignItems: "center",
                  justifyContent: "center",
                  minWidth: 32,
                  minHeight: 32,
                }}
              >
                ×
              </button>
            }
            onClose={(event) => {
              event.preventDefault();
              change((next) => next.delete("variant"));
            }}
          >
            Variant: {variantSku}
          </Tag>
        ) : null}
      </div>
      {failureAlert && rows.length === 0 ? failureAlert : null}
      <Spin spinning={query.isFetching && !query.isFetchingNextPage}>
        {rows.length === 0 ? (
          empty
        ) : phone ? (
          <ul className="backroom-cards">
            {rows.map((row) => (
              <li key={row.id}>
                <Card size="small" title={row.variant.sku}>
                  <div className="backroom-card-details">
                    <span>
                      {row.variant.name} · {row.product.name}
                    </span>
                    <span>
                      <Change delta={row.delta} />
                      {" · "}
                      {reasonLabels.get(row.reason) ?? row.reason}
                    </span>
                    <Typography.Text type="secondary">
                      <time dateTime={row.created_at} title={row.created_at}>
                        {formatDate(row.created_at)}
                      </time>
                      {row.staff ? ` · ${row.staff.name}` : ""}
                    </Typography.Text>
                    {row.note ? <span>{row.note}</span> : null}
                  </div>
                </Card>
              </li>
            ))}
          </ul>
        ) : (
          <Table<StockMovement>
            dataSource={rows}
            rowKey="id"
            pagination={false}
            // Fixed widths and one-line cells: loading a page of long notes
            // does not change the height of the rows on screen.
            tableLayout="fixed"
          >
            <Table.Column<StockMovement>
              title="Date"
              dataIndex="created_at"
              width={170}
              className="backroom-nowrap"
              render={(value: string) => (
                <time dateTime={value} title={value}>
                  {formatDate(value)}
                </time>
              )}
            />
            <Table.Column<StockMovement>
              title="SKU"
              dataIndex={["variant", "sku"]}
              width={180}
              className="backroom-nowrap"
              ellipsis={{ showTitle: false }}
              render={(sku: string) => <span title={sku}>{sku}</span>}
            />
            <Table.Column<StockMovement>
              title="Product"
              dataIndex={["product", "name"]}
              // A share of the table, not the leftover: with every other
              // column fixed, the leftover was 74 px and cut names to "Basi…".
              width="18%"
              ellipsis={{ showTitle: false }}
              render={(name: string) => <span title={name}>{name}</span>}
            />
            <Table.Column<StockMovement>
              title="Change"
              dataIndex="delta"
              width={130}
              align="right"
              render={(delta: number) => <Change delta={delta} />}
            />
            <Table.Column<StockMovement>
              title="Reason"
              dataIndex="reason"
              width={120}
              render={(reason: string) => reasonLabels.get(reason) ?? reason}
            />
            <Table.Column<StockMovement>
              title="By"
              width={160}
              ellipsis={{ showTitle: false }}
              render={(_, row) => {
                const name = row.staff?.name ?? dash;
                return <span title={name}>{name}</span>;
              }}
            />
            <Table.Column<StockMovement>
              title="Note"
              dataIndex="note"
              render={(note: string | null) => <Note note={note} />}
            />
          </Table>
        )}
      </Spin>
      {rows.length > 0 ? (
        <div style={{ marginTop: 16, textAlign: "center" }}>
          <div ref={sentinel} aria-hidden="true" style={{ height: 1 }} />
          {failureAlert}
          {hasMore && !showFailure ? (
            // Not `disabled`: the button keeps the keyboard focus while the
            // page loads, so the user is still on it when the rows arrive.
            // `loadMore` ignores a click while a page is on its way.
            <Button
              className="backroom-touch"
              aria-disabled={busy}
              onClick={loadMore}
            >
              {query.isFetchingNextPage ? "Loading…" : "Load more"}
            </Button>
          ) : null}
          {!hasMore && settled && !showFailure ? (
            <Typography.Text type="secondary">
              No more movements.
            </Typography.Text>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
