import { getDefaultSortOrder, useTable } from "@refinedev/antd";
import { useDelete, useInvalidate } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Empty,
  Form,
  Grid,
  Input,
  Pagination,
  Select,
  Space,
  Spin,
  Table,
  Typography,
} from "antd";
import dayjs from "dayjs";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useAccess } from "../../access";
import type { Supplier } from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { deletePath, editPath, Icon, plusPath, searchPath } from "../../icons";
import { EditSupplierDrawer, useSupplierDrawer } from "./form-drawer";

type SearchValues = { name?: string };

const searchDelayMs = 300;
const undoWindowMs = 5000;
const pageSizes = [10, 20, 50, 100];
const dash = "–";

function formatUpdated(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

function total(n: number): string {
  return n === 1 ? "1 supplier" : `${n} suppliers`;
}

// A row whose deletion has been asked for. Refine's undoable mode takes the
// row out of its cache at once, so the page keeps its own copy to show it
// where it was, dimmed, until the request has settled. While `phase` is
// "undo" the Undo button works; later the request is on its way and nothing
// can stop it.
type Pending = {
  supplier: Supplier;
  index: number; // where the row was on screen
  view: string; // the page, sort and search it was on
  phase: "undo" | "sending";
};

// Undo is taken away this long before the window ends, so that a click can
// never meet a request that has already left: Refine sends it only after the
// full window (its countdown ticks once a second and never early).
const sendingLeadMs = 500;

const sortOptions = [
  { value: "name:asc", label: "Name (A–Z)" },
  { value: "name:desc", label: "Name (Z–A)" },
  { value: "email:asc", label: "Email (A–Z)" },
  { value: "updated_at:desc", label: "Recently updated" },
];

// The pending rows back in the places they were taken from, if the view is
// the one they were taken from.
function withPending(
  rows: Supplier[],
  pending: Record<string, Pending>,
  view: string,
): Supplier[] {
  const merged = [...rows];
  const missing = Object.values(pending)
    .filter(
      (item) =>
        item.view === view &&
        !merged.some((row) => row.id === item.supplier.id),
    )
    .sort((a, b) => a.index - b.index);
  for (const item of missing) {
    merged.splice(Math.min(item.index, merged.length), 0, item.supplier);
  }
  return merged;
}

export function SupplierListPage() {
  const { notification } = AntdApp.useApp();
  const { mutateAsync: deleteOne } = useDelete<Supplier, RequestError>();
  const invalidate = useInvalidate();
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  // What the user may do to a supplier: a control they may not use is absent.
  const { can } = useAccess();
  const canCreate = can("suppliers", "create");
  const canEdit = can("suppliers", "edit");
  const canDelete = can("suppliers", "delete");
  const create = useSupplierDrawer("create");
  // The supplier being edited. `n` changes with every click, so the drawer is
  // mounted afresh even for the supplier that was just closed.
  const [editing, setEditing] = useState<{ id: string; n: number }>();
  const edit = (id: string) =>
    setEditing((current) => ({ id, n: (current?.n ?? 0) + 1 }));

  const {
    tableProps,
    tableQuery,
    searchFormProps,
    filters,
    sorters,
    setSorters,
    currentPage,
    setCurrentPage,
    pageSize,
    setPageSize,
  } = useTable<Supplier, RequestError, SearchValues>({
    resource: "suppliers",
    syncWithLocation: true,
    pagination: { pageSize: 20 },
    sorters: { initial: [{ field: "name", order: "asc" }] },
    // A search replaces the previous one; without this an empty search
    // would merge into it and change nothing.
    filters: { defaultBehavior: "replace" },
    onSearch: ({ name }) => {
      const query = (name ?? "").trim();
      return query === ""
        ? []
        : [{ field: "name", operator: "contains", value: query }];
    },
    // The page shows a failure inline, with Retry.
    errorNotification: false,
    queryOptions: { retry: false },
  });

  // The search box is a form that `useTable` fills from the URL and submits
  // into the `name` filter. Typing submits it once the user has stopped for a
  // moment (Enter submits at once).
  const searchForm = searchFormProps.form;
  const searchTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(searchTimer.current), []);

  function searchSoon() {
    clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(() => searchForm?.submit(), searchDelayMs);
  }

  function clearSearch() {
    searchForm?.setFieldsValue({ name: "" });
    searchForm?.submit();
  }

  const applied = (() => {
    const filter = filters.find(
      (item) =>
        "field" in item &&
        item.field === "name" &&
        item.operator === "contains",
    );
    return filter && typeof filter.value === "string" ? filter.value : "";
  })();

  const refresh = () =>
    void invalidate({ resource: "suppliers", invalidates: ["list", "many"] });

  // What the table shows. A load that failed leaves the last rows that did
  // load on screen (TanStack drops the data of a query key that fails).
  const answer = tableQuery.data;
  const [kept, setKept] = useState<typeof answer>();
  if (answer && kept !== answer) {
    setKept(answer);
  }
  const failure = tableQuery.error;
  const loaded = answer ?? (failure ? kept : undefined);
  const loadedRows = loaded?.data ?? [];

  // Deleting: see `Pending`.
  const view = JSON.stringify([currentPage, pageSize, sorters, filters]);
  const [pending, setPending] = useState<Record<string, Pending>>({});
  const cancels = useRef<Record<string, () => void>>({});
  const timers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  // Deletions that were pending together: Refine puts back, on undo or on a
  // failure, the rows it saw when it started, which can be stale for them.
  const overlapped = useRef(new Set<string>());
  useEffect(() => {
    const running = timers.current;
    return () => Object.values(running).forEach(clearTimeout);
  }, []);

  const rows = withPending(loadedRows, pending, view);
  const restored = rows.length - loadedRows.length;
  const count = (loaded?.total ?? 0) + restored;

  function settle(id: string) {
    clearTimeout(timers.current[id]);
    delete timers.current[id];
    delete cancels.current[id];
    setPending((current) => {
      const rest = { ...current };
      delete rest[id];
      return rest;
    });
    if (overlapped.current.delete(id)) {
      refresh();
    }
  }

  function undo(id: string) {
    cancels.current[id]?.();
  }

  function remove(supplier: Supplier) {
    const id = supplier.id;
    if (Object.keys(pending).length > 0) {
      overlapped.current.add(id);
      Object.keys(pending).forEach((other) => overlapped.current.add(other));
    }
    setPending((current) => ({
      ...current,
      [id]: {
        supplier,
        index: rows.findIndex((row) => row.id === id),
        view,
        phase: "undo",
      },
    }));
    deleteOne({
      resource: "suppliers",
      id,
      mutationMode: "undoable",
      undoableTimeout: undoWindowMs,
      // Not refetched after every outcome (see below): a 401 would refetch the
      // list into a second sign-out.
      invalidates: [],
      // Giving `onCancel` makes Refine's own countdown silent: the Undo is
      // the row's. This runs when Refine starts the window.
      onCancel: (cancelMutation) => {
        cancels.current[id] = cancelMutation;
        timers.current[id] = setTimeout(() => {
          delete cancels.current[id];
          setPending((current) =>
            current[id]
              ? { ...current, [id]: { ...current[id], phase: "sending" } }
              : current,
          );
        }, undoWindowMs - sendingLeadMs);
      },
      successNotification: false,
      errorNotification: false,
    })
      .then(() => {
        settle(id);
        refresh();
        notification.success({
          key: `supplier-deleted-${id}`,
          message: `Deleted “${supplier.name}”.`,
        });
      })
      .catch((error: unknown) => {
        settle(id);
        if (!isRequestError(error)) {
          return; // Undo: the row is back, nothing was sent
        }
        if (error.statusCode === 401) {
          return; // ends the session (Refine's `onError`)
        }
        if (error.statusCode === 404) {
          refresh(); // already gone: the list was out of date
          return;
        }
        if (error.statusCode === 409 && error.message === "record is in use") {
          notification.error({
            key: `supplier-delete-error-${id}`,
            message: "Cannot delete supplier",
            description: `“${supplier.name}” is used by a purchase order.`,
          });
          return;
        }
        notification.error({
          key: `supplier-delete-error-${id}`,
          message: "Could not delete supplier",
          description: failureMessage(error, "Try again."),
        });
      });
  }

  // A page past the end (the last row of the last page was deleted, or an old
  // link): go to the last page that has rows.
  const lastPage = Math.max(1, Math.ceil((loaded?.total ?? 0) / pageSize));
  useEffect(() => {
    if (
      tableQuery.isSuccess &&
      !tableQuery.isPlaceholderData &&
      (loaded?.total ?? 0) > 0 &&
      rows.length === 0 &&
      currentPage > lastPage
    ) {
      setCurrentPage(lastPage);
    }
  });

  const emptyDatabase =
    tableQuery.isSuccess &&
    !tableQuery.isPlaceholderData &&
    loaded?.total === 0 &&
    rows.length === 0 &&
    applied === "";

  const emptyText = !tableQuery.isFetched ? null : applied !== "" ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description={`No suppliers match “${applied}”.`}
    >
      <Button type="link" onClick={clearSearch}>
        Clear search
      </Button>
    </Empty>
  ) : (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No suppliers yet."
    />
  );

  // Ant Design sorts a focused header on Enter only, and swallows other keys
  // before a column's own handler sees them. A header is a button to a
  // keyboard, so Space is handled here, on the way up.
  function spaceSorts(event: KeyboardEvent<HTMLElement>) {
    const header = (event.target as HTMLElement).closest?.(
      "th.ant-table-column-has-sorters",
    );
    if (event.key === " " && header instanceof HTMLElement) {
      event.preventDefault();
      header.click();
    }
  }

  // What takes the place of the buttons of a row that is being deleted.
  function undoOrWait(supplier: Supplier) {
    return pending[supplier.id]?.phase === "undo" ? (
      <Button
        // The same height as the buttons it replaces, so the row keeps its height.
        size="middle"
        // Delete left the page when it was pressed: put focus on what replaced it.
        autoFocus
        className={phone ? "backroom-touch" : ""}
        aria-label={`Undo deleting ${supplier.name}`}
        onClick={() => undo(supplier.id)}
      >
        Undo
      </Button>
    ) : (
      <span role="status" aria-label={`Deleting ${supplier.name}`}>
        <Spin size="small" />
      </span>
    );
  }

  function nameCell(supplier: Supplier) {
    return pending[supplier.id] ? (
      // On one line, so the row keeps its height and the rows below stay put.
      <>
        {supplier.name}
        <Typography.Text type="secondary" className="backroom-deleting">
          Deleting…
        </Typography.Text>
      </>
    ) : (
      supplier.name
    );
  }

  const showFailure = failure && failure.statusCode !== 401;
  const showList = !(showFailure && rows.length === 0);

  return (
    <div>
      <div
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 12,
        }}
      >
        <Typography.Title level={2} style={{ margin: 0 }}>
          Suppliers
        </Typography.Title>
        {emptyDatabase || !canCreate ? null : (
          <Button
            type="primary"
            icon={<Icon path={plusPath} />}
            onClick={() => create.show()}
          >
            New supplier
          </Button>
        )}
      </div>
      {/* Kept mounted while hidden: `useTable` fills this form's fields. */}
      <Form
        {...searchFormProps}
        onValuesChange={searchSoon}
        onFinish={(values) => {
          clearTimeout(searchTimer.current);
          return searchFormProps.onFinish?.(values);
        }}
        style={{
          margin: "16px 0",
          ...(emptyDatabase ? { display: "none" } : {}),
        }}
      >
        <Form.Item name="name" noStyle>
          <Input
            allowClear
            placeholder="Search by name"
            aria-label="Search by name"
            prefix={<Icon path={searchPath} />}
            style={{ maxWidth: 360 }}
          />
        </Form.Item>
      </Form>
      {phone && !emptyDatabase ? (
        <div className="backroom-sort">
          <label htmlFor="supplier-sort">Sort by</label>
          <Select
            id="supplier-sort"
            options={sortOptions}
            value={
              sorters[0] ? `${sorters[0].field}:${sorters[0].order}` : null
            }
            onChange={(value: string) => {
              const [field = "name", order = "asc"] = value.split(":");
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
              : "Could not load suppliers."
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
          description="No suppliers yet."
        >
          {canCreate ? (
            <Button type="primary" onClick={() => create.show()}>
              New supplier
            </Button>
          ) : null}
        </Empty>
      ) : !showList ? null : phone ? (
        <Spin spinning={tableQuery.isFetching}>
          {rows.length === 0 ? (
            tableQuery.isFetched ? (
              emptyText
            ) : null
          ) : (
            <ul className="backroom-cards">
              {rows.map((supplier) => (
                <li key={supplier.id}>
                  <Card
                    size="small"
                    className={
                      pending[supplier.id] ? "backroom-pending-card" : ""
                    }
                    title={nameCell(supplier)}
                  >
                    <div className="backroom-card-details">
                      {supplier.phone ? (
                        <a href={`tel:${supplier.phone}`}>{supplier.phone}</a>
                      ) : null}
                      {supplier.email ? (
                        <a href={`mailto:${supplier.email}`}>
                          {supplier.email}
                        </a>
                      ) : null}
                      <Typography.Text type="secondary">
                        Updated{" "}
                        <time
                          dateTime={supplier.updated_at}
                          title={supplier.updated_at}
                        >
                          {formatUpdated(supplier.updated_at)}
                        </time>
                      </Typography.Text>
                    </div>
                    <div className="backroom-card-actions">
                      {pending[supplier.id] ? (
                        undoOrWait(supplier)
                      ) : (
                        <>
                          {canEdit ? (
                            <Button
                              className="backroom-touch"
                              aria-label={`Edit ${supplier.name}`}
                              icon={<Icon path={editPath} outline />}
                              onClick={() => edit(supplier.id)}
                            >
                              Edit
                            </Button>
                          ) : null}
                          {canDelete ? (
                            <Button
                              danger
                              className="backroom-touch"
                              aria-label={`Delete ${supplier.name}`}
                              icon={<Icon path={deletePath} outline />}
                              onClick={() => remove(supplier)}
                            >
                              Delete
                            </Button>
                          ) : null}
                        </>
                      )}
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
          <Table<Supplier>
            {...tableProps}
            dataSource={rows}
            rowKey="id"
            rowClassName={(supplier) =>
              pending[supplier.id] ? "backroom-pending" : ""
            }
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
            <Table.Column<Supplier>
              title="Name"
              dataIndex="name"
              sorter
              sortDirections={["ascend", "descend"]}
              sortOrder={getDefaultSortOrder("name", sorters) ?? null}
              render={(_, supplier) => nameCell(supplier)}
            />
            <Table.Column<Supplier>
              title="Phone"
              dataIndex="phone"
              className="backroom-nowrap"
              render={(value: string | null) => value ?? dash}
            />
            <Table.Column<Supplier>
              title="Email"
              dataIndex="email"
              sorter
              sortDirections={["ascend", "descend"]}
              sortOrder={getDefaultSortOrder("email", sorters) ?? null}
              render={(value: string | null) => value ?? dash}
            />
            <Table.Column<Supplier>
              title="Updated"
              dataIndex="updated_at"
              className="backroom-nowrap"
              sorter
              sortDirections={["ascend", "descend"]}
              sortOrder={getDefaultSortOrder("updated_at", sorters) ?? null}
              render={(value: string) => (
                <time dateTime={value} title={value}>
                  {formatUpdated(value)}
                </time>
              )}
            />
            {canEdit || canDelete ? (
              <Table.Column<Supplier>
                title="Actions"
                key="actions"
                width={104}
                className="backroom-actions"
                render={(_, supplier) =>
                  pending[supplier.id] ? (
                    undoOrWait(supplier)
                  ) : (
                    <Space size={4}>
                      {canEdit ? (
                        <Button
                          type="text"
                          aria-label={`Edit ${supplier.name}`}
                          title="Edit"
                          icon={<Icon path={editPath} outline />}
                          onClick={() => edit(supplier.id)}
                        />
                      ) : null}
                      {canDelete ? (
                        <Button
                          type="text"
                          danger
                          aria-label={`Delete ${supplier.name}`}
                          title="Delete"
                          icon={<Icon path={deletePath} outline />}
                          onClick={() => remove(supplier)}
                        />
                      ) : null}
                    </Space>
                  )
                }
              />
            ) : null}
          </Table>
        </div>
      )}
      {create.node}
      {editing ? (
        <EditSupplierDrawer
          key={`${editing.id}-${editing.n}`}
          id={editing.id}
          onClosed={() => setEditing(undefined)}
        />
      ) : null}
    </div>
  );
}
