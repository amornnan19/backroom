import { getDefaultSortOrder, useTable } from "@refinedev/antd";
import type { CrudFilter } from "@refinedev/core";
import {
  Alert,
  Button,
  Card,
  Empty,
  Grid,
  Input,
  Pagination,
  Select,
  Spin,
  Table,
  Typography,
} from "antd";
import dayjs from "dayjs";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import type { StockLevel } from "../../api";
import {
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { branchLabel, useShellBranch } from "../../branch";
import { Icon, searchPath } from "../../icons";

// The stock levels of the branch in the URL, read-only: the first screen whose
// rows belong to a branch. Adjusting and the movement history come later. It
// follows `pages/suppliers/list.tsx`; the search box is an `or` group over the
// SKU and the names, kept in the URL like the products list's.

const searchDelayMs = 300;
const pageSizes = [10, 20, 50, 100];
const searchFields = ["variant.sku", "variant.name", "product.name"];

const sortOptions = [
  { value: "variant.sku:asc", label: "SKU (A–Z)" },
  { value: "variant.sku:desc", label: "SKU (Z–A)" },
  { value: "on_hand:desc", label: "On hand (most first)" },
  { value: "on_hand:asc", label: "On hand (fewest first)" },
  { value: "updated_at:desc", label: "Recently updated" },
];

function formatUpdated(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

function total(n: number): string {
  return n === 1 ? "1 item" : `${n} items`;
}

function searchFilters(search: string): CrudFilter[] {
  const text = search.trim();
  return text === ""
    ? []
    : [
        {
          operator: "or",
          value: searchFields.map((field) => ({
            field,
            operator: "contains" as const,
            value: text,
          })),
        },
      ];
}

// The text in the URL's `or` group (a value from the URL may be an object
// where a list was written with one item).
function searchOf(filters: CrudFilter[]): string {
  for (const filter of filters) {
    if (filter.operator !== "or") {
      continue;
    }
    const parts: unknown[] = Array.isArray(filter.value)
      ? filter.value
      : Object.values(filter.value ?? {});
    for (const part of parts) {
      const found = part as Partial<CrudFilter> & { value?: unknown };
      if (
        "field" in found &&
        typeof found.field === "string" &&
        searchFields.includes(found.field) &&
        found.operator === "contains" &&
        typeof found.value === "string"
      ) {
        return found.value;
      }
    }
  }
  return "";
}

function Numbers({ level }: { level: StockLevel }) {
  return (
    // Each figure stays whole; the line may wrap between them on a narrow
    // phone.
    <span className="backroom-num">
      <span className="backroom-nowrap">On hand {level.on_hand}</span>
      {" · "}
      <span className="backroom-nowrap">Reserved {level.reserved}</span>
      {" · "}
      <span className="backroom-nowrap">Available {level.available}</span>
    </span>
  );
}

export function StockListPage() {
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  const { active } = useShellBranch();

  const {
    tableProps,
    tableQuery,
    filters,
    setFilters,
    sorters,
    setSorters,
    currentPage,
    setCurrentPage,
    pageSize,
    setPageSize,
  } = useTable<StockLevel, RequestError>({
    resource: "stock-levels",
    syncWithLocation: true,
    pagination: { pageSize: 20 },
    sorters: { initial: [{ field: "variant.sku", order: "asc" }] },
    filters: { defaultBehavior: "replace" },
    // The page shows a failure inline, with Retry.
    errorNotification: false,
    queryOptions: { retry: false },
  });

  // The search box. Typing is applied once the user has stopped for a moment
  // (Enter applies at once); what is in the URL fills the box when the page
  // opens, and again whenever it changes while the user is not typing.
  const applied = searchOf(filters);
  const [text, setText] = useState(applied);
  const [typing, setTyping] = useState(false);
  const [seen, setSeen] = useState(applied);
  if (applied !== seen) {
    setSeen(applied);
    if (!typing) {
      setText(applied);
    }
  }
  const searchTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(searchTimer.current), []);

  function submitSearch(value: string) {
    clearTimeout(searchTimer.current);
    setTyping(false);
    setFilters(searchFilters(value), "replace");
    setCurrentPage(1);
  }

  function typeSearch(value: string) {
    setText(value);
    setTyping(true);
    clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(() => submitSearch(value), searchDelayMs);
  }

  function clearSearch() {
    setText("");
    submitSearch("");
  }

  // What the table shows. A load that failed leaves the last rows that did
  // load on screen (TanStack drops the data of a query key that fails).
  const answer = tableQuery.data;
  const [kept, setKept] = useState<typeof answer>();
  if (answer && kept !== answer) {
    setKept(answer);
  }
  const failure = tableQuery.error;
  const loaded = answer ?? (failure ? kept : undefined);
  const rows = loaded?.data ?? [];
  const count = loaded?.total ?? 0;

  // A page past the end (an old link): go to the last page that has rows.
  const lastPage = Math.max(1, Math.ceil(count / pageSize));
  useEffect(() => {
    if (
      tableQuery.isSuccess &&
      !tableQuery.isPlaceholderData &&
      count > 0 &&
      rows.length === 0 &&
      currentPage > lastPage
    ) {
      setCurrentPage(lastPage);
    }
  });

  const emptyDatabase =
    tableQuery.isSuccess &&
    !tableQuery.isPlaceholderData &&
    count === 0 &&
    rows.length === 0 &&
    applied === "";

  const emptyText = !tableQuery.isFetched ? null : applied !== "" ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No stock matches your search."
    >
      <Button type="link" onClick={clearSearch}>
        Clear search
      </Button>
    </Empty>
  ) : (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No stock in this branch yet."
    />
  );

  // Ant Design sorts a focused header on Enter only; Space is handled here,
  // on the way up (as on the suppliers list).
  function spaceSorts(event: KeyboardEvent<HTMLElement>) {
    const header = (event.target as HTMLElement).closest?.(
      "th.ant-table-column-has-sorters",
    );
    if (event.key === " " && header instanceof HTMLElement) {
      event.preventDefault();
      header.click();
    }
  }

  const showFailure = failure && failure.statusCode !== 401;
  const showList = !(showFailure && rows.length === 0);
  const sortColumn = (field: string) => ({
    key: field,
    sorter: true,
    sortDirections: ["ascend", "descend"] as ("ascend" | "descend")[],
    sortOrder: getDefaultSortOrder(field, sorters) ?? null,
  });

  return (
    <div>
      <Typography.Title level={2} style={{ margin: 0 }}>
        Stock
      </Typography.Title>
      {active ? (
        <Typography.Paragraph type="secondary" style={{ margin: "4px 0 0" }}>
          Branch: {branchLabel(active)}
        </Typography.Paragraph>
      ) : null}
      {emptyDatabase ? null : (
        <div style={{ margin: "16px 0" }}>
          <Input
            allowClear
            placeholder="Search by SKU or name"
            aria-label="Search by SKU or name"
            prefix={<Icon path={searchPath} />}
            style={{ maxWidth: 360 }}
            value={text}
            onChange={(event) => typeSearch(event.target.value)}
            onPressEnter={() => submitSearch(text)}
          />
        </div>
      )}
      {phone && !emptyDatabase ? (
        <div className="backroom-sort">
          <label htmlFor="stock-sort">Sort by</label>
          <Select
            id="stock-sort"
            options={sortOptions}
            value={
              sorters[0] ? `${sorters[0].field}:${sorters[0].order}` : null
            }
            onChange={(value: string) => {
              const [field = "variant.sku", order = "asc"] = value.split(":");
              setSorters([{ field, order: order === "desc" ? "desc" : "asc" }]);
            }}
            style={{ flex: 1 }}
          />
        </div>
      ) : null}
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load stock."
          }
          action={
            <Button size="small" onClick={() => void tableQuery.refetch()}>
              Retry
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {emptyDatabase ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="No stock in this branch yet."
        />
      ) : !showList ? null : phone ? (
        <Spin spinning={tableQuery.isFetching}>
          {rows.length === 0 ? (
            tableQuery.isFetched ? (
              emptyText
            ) : null
          ) : (
            <ul className="backroom-cards">
              {rows.map((level) => (
                <li key={level.id}>
                  <Card size="small" title={level.variant.sku}>
                    <div className="backroom-card-details">
                      <span>
                        {level.variant.name} · {level.product.name}
                      </span>
                      <Numbers level={level} />
                      <Typography.Text type="secondary">
                        Updated{" "}
                        <time
                          dateTime={level.updated_at}
                          title={level.updated_at}
                        >
                          {formatUpdated(level.updated_at)}
                        </time>
                      </Typography.Text>
                    </div>
                  </Card>
                </li>
              ))}
            </ul>
          )}
          <div className="backroom-card-pager">
            <Typography.Text type="secondary">{total(count)}</Typography.Text>
            <Pagination
              simple
              current={currentPage}
              pageSize={pageSize}
              total={count}
              showSizeChanger={false}
              onChange={(page, size) => {
                setPageSize(size);
                setCurrentPage(page);
              }}
            />
          </div>
        </Spin>
      ) : (
        <div onKeyDown={spaceSorts}>
          <Table<StockLevel>
            {...tableProps}
            dataSource={rows}
            rowKey="id"
            // Rows stay while the next page loads; the table shows its own
            // loading state instead of being replaced.
            loading={tableQuery.isFetching}
            locale={{ emptyText }}
            pagination={
              tableProps.pagination === false
                ? false
                : {
                    ...tableProps.pagination,
                    total: count,
                    showSizeChanger: true,
                    pageSizeOptions: pageSizes,
                    showTotal: (n) => total(n),
                    hideOnSinglePage: false,
                  }
            }
          >
            <Table.Column<StockLevel>
              title="SKU"
              dataIndex={["variant", "sku"]}
              className="backroom-nowrap"
              {...sortColumn("variant.sku")}
            />
            <Table.Column<StockLevel>
              title="Variant"
              dataIndex={["variant", "name"]}
            />
            <Table.Column<StockLevel>
              title="Product"
              dataIndex={["product", "name"]}
            />
            <Table.Column<StockLevel>
              title="On hand"
              dataIndex="on_hand"
              align="right"
              className="backroom-num backroom-nowrap"
              {...sortColumn("on_hand")}
            />
            <Table.Column<StockLevel>
              title="Reserved"
              dataIndex="reserved"
              align="right"
              className="backroom-num backroom-nowrap"
            />
            <Table.Column<StockLevel>
              title="Available"
              dataIndex="available"
              align="right"
              className="backroom-num backroom-nowrap"
            />
            <Table.Column<StockLevel>
              title="Updated"
              dataIndex="updated_at"
              className="backroom-nowrap"
              render={(value: string) => (
                <time dateTime={value} title={value}>
                  {formatUpdated(value)}
                </time>
              )}
              {...sortColumn("updated_at")}
            />
          </Table>
        </div>
      )}
    </div>
  );
}
