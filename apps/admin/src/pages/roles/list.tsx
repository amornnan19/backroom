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
import { useNavigate } from "react-router";
import { NoPermission, useAccess } from "../../access";
import type { Role } from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { useCatalogue, useHeldPermissions } from "./data";
import { deletePath, editPath, Icon, plusPath, searchPath } from "../../icons";

type SearchValues = { name?: string };

const searchDelayMs = 300;
const undoWindowMs = 5000;
const pageSizes = [10, 20, 50, 100];

function formatUpdated(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

function total(n: number): string {
  return n === 1 ? "1 role" : `${n} roles`;
}

// A row whose deletion has been asked for. Refine's undoable mode takes the
// row out of its cache at once, so the page keeps its own copy to show it
// where it was, dimmed, until the request has settled. While `phase` is
// "undo" the Undo button works; later the request is on its way and nothing
// can stop it.
type Pending = {
  role: Role;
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
  { value: "updated_at:desc", label: "Recently updated" },
];

// The pending rows back in the places they were taken from, if the view is
// the one they were taken from.
function withPending(
  rows: Role[],
  pending: Record<string, Pending>,
  view: string,
): Role[] {
  const merged = [...rows];
  const missing = Object.values(pending)
    .filter(
      (item) =>
        item.view === view && !merged.some((row) => row.id === item.role.id),
    )
    .sort((a, b) => a.index - b.index);
  for (const item of missing) {
    merged.splice(Math.min(item.index, merged.length), 0, item.role);
  }
  return merged;
}

export function RoleListPage() {
  const { notification } = AntdApp.useApp();
  const { mutateAsync: deleteOne } = useDelete<Role, RequestError>();
  const invalidate = useInvalidate();
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  const navigate = useNavigate();
  const branchPath = useBranchPath();
  // What the user may do to a role: a control they may not use is absent.
  const { can } = useAccess();
  const canCreate = can("roles", "create");
  const canEdit = can("roles", "edit");
  const canDelete = can("roles", "delete");
  const permissionCount = useCatalogue().size;
  // A role that grants a permission the user does not hold cannot be deleted by
  // them: the server refuses it, so the control is replaced by a note.
  const held = useHeldPermissions();
  const lockedFor = (role: Role) =>
    held !== undefined && role.permissions.some((p) => !held.has(p));
  const create = () => navigate(branchPath("/roles/new"));
  const edit = (id: string) => navigate(branchPath(`/roles/${id}/edit`));
  // Why a delete was refused, shown above the list until it is closed.
  const [deleteProblem, setDeleteProblem] = useState<string>();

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
  } = useTable<Role, RequestError, SearchValues>({
    resource: "roles",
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
    void invalidate({ resource: "roles", invalidates: ["list", "many"] });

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

  function remove(role: Role) {
    const id = role.id;
    if (Object.keys(pending).length > 0) {
      overlapped.current.add(id);
      Object.keys(pending).forEach((other) => overlapped.current.add(other));
    }
    setPending((current) => ({
      ...current,
      [id]: {
        role,
        index: rows.findIndex((row) => row.id === id),
        view,
        phase: "undo",
      },
    }));
    deleteOne({
      resource: "roles",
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
          key: `role-deleted-${id}`,
          message: `Deleted “${role.name}”.`,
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
        if (
          error.statusCode === 409 &&
          error.message === "role is assigned to staff"
        ) {
          setDeleteProblem(
            `“${role.name}” is assigned to staff and cannot be deleted.`,
          );
          return;
        }
        if (
          error.statusCode === 409 &&
          error.message === "role has an open invitation"
        ) {
          setDeleteProblem(
            `“${role.name}” has an open invitation and cannot be deleted.`,
          );
          return;
        }
        if (error.statusCode === 422 && error.errors?.["permissions"]) {
          setDeleteProblem(
            `“${role.name}” grants a permission you do not hold, so you cannot delete it.`,
          );
          return;
        }
        if (error.statusCode === 403) {
          setDeleteProblem("You do not have permission to delete roles.");
          return;
        }
        setDeleteProblem(
          `Could not delete “${role.name}”. ${failureMessage(error, "Try again.")}`,
        );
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

  // Roles cannot be listed without `roles:list`: a page that says so, not an
  // empty table.
  const forbidden = failure?.statusCode === 403;
  const emptyDatabase =
    tableQuery.isSuccess &&
    !tableQuery.isPlaceholderData &&
    loaded?.total === 0 &&
    rows.length === 0 &&
    applied === "";

  const emptyText = !tableQuery.isFetched ? null : applied !== "" ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description={`No roles match “${applied}”.`}
    >
      <Button type="link" onClick={clearSearch}>
        Clear search
      </Button>
    </Empty>
  ) : (
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No roles yet." />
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
  function undoOrWait(role: Role) {
    return pending[role.id]?.phase === "undo" ? (
      <Button
        // The same height as the buttons it replaces, so the row keeps its height.
        size="middle"
        // Delete left the page when it was pressed: put focus on what replaced it.
        autoFocus
        className={phone ? "backroom-touch" : ""}
        aria-label={`Undo deleting ${role.name}`}
        onClick={() => undo(role.id)}
      >
        Undo
      </Button>
    ) : (
      <span role="status" aria-label={`Deleting ${role.name}`}>
        <Spin size="small" />
      </span>
    );
  }

  function nameCell(role: Role) {
    return pending[role.id] ? (
      // On one line, so the row keeps its height and the rows below stay put.
      <>
        {role.name}
        <Typography.Text type="secondary" className="backroom-deleting">
          Deleting…
        </Typography.Text>
      </>
    ) : (
      role.name
    );
  }

  const showFailure = failure && failure.statusCode !== 401 && !forbidden;
  const showList = !(showFailure && rows.length === 0);

  if (forbidden) {
    return <NoPermission />;
  }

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
          Roles
        </Typography.Title>
        {emptyDatabase || !canCreate ? null : (
          <Button
            type="primary"
            icon={<Icon path={plusPath} />}
            onClick={create}
          >
            New role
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
          <label htmlFor="role-sort">Sort by</label>
          <Select
            id="role-sort"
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
      {deleteProblem !== undefined ? (
        <Alert
          type="error"
          showIcon
          closable
          message={deleteProblem}
          onClose={() => setDeleteProblem(undefined)}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load roles."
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
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No roles yet.">
          {canCreate ? (
            <Button type="primary" onClick={create}>
              New role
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
              {rows.map((role) => (
                <li key={role.id}>
                  <Card
                    size="small"
                    className={pending[role.id] ? "backroom-pending-card" : ""}
                    title={nameCell(role)}
                  >
                    <div className="backroom-card-details">
                      <Typography.Text>
                        {role.permissions.length} of {permissionCount}{" "}
                        permissions
                      </Typography.Text>
                      <Typography.Text>
                        {role.staff_count === 1
                          ? "1 staff member"
                          : `${role.staff_count} staff members`}
                      </Typography.Text>
                      <Typography.Text type="secondary">
                        Updated{" "}
                        <time
                          dateTime={role.updated_at}
                          title={role.updated_at}
                        >
                          {formatUpdated(role.updated_at)}
                        </time>
                      </Typography.Text>
                    </div>
                    <div className="backroom-card-actions">
                      {pending[role.id] ? (
                        undoOrWait(role)
                      ) : (
                        <>
                          {canEdit ? (
                            <Button
                              className="backroom-touch"
                              aria-label={`Edit ${role.name}`}
                              icon={<Icon path={editPath} outline />}
                              onClick={() => edit(role.id)}
                            >
                              Edit
                            </Button>
                          ) : null}
                          {canDelete ? (
                            <Button
                              danger
                              disabled={role.staff_count > 0 || lockedFor(role)}
                              className={`backroom-touch${role.staff_count > 0 || lockedFor(role) ? " backroom-two-line" : ""}`}
                              aria-label={`Delete ${role.name}`}
                              icon={<Icon path={deletePath} outline />}
                              onClick={() => remove(role)}
                            >
                              Delete
                              {role.staff_count > 0 || lockedFor(role) ? (
                                <Typography.Text
                                  type="secondary"
                                  className="backroom-menu-reason"
                                >
                                  {role.staff_count > 0
                                    ? "Assigned to staff"
                                    : "Locked: you do not hold all its permissions"}
                                </Typography.Text>
                              ) : null}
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
          <Table<Role>
            {...tableProps}
            dataSource={rows}
            rowKey="id"
            rowClassName={(role) =>
              pending[role.id] ? "backroom-pending" : ""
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
            <Table.Column<Role>
              title="Name"
              dataIndex="name"
              sorter
              sortDirections={["ascend", "descend"]}
              sortOrder={getDefaultSortOrder("name", sorters) ?? null}
              render={(_, role) => nameCell(role)}
            />
            <Table.Column<Role>
              title="Permissions"
              dataIndex="permissions"
              className="backroom-nowrap backroom-num"
              render={(value: string[]) =>
                `${value.length} of ${permissionCount}`
              }
            />
            <Table.Column<Role>
              title="Staff"
              dataIndex="staff_count"
              className="backroom-num"
            />
            <Table.Column<Role>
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
              <Table.Column<Role>
                title="Actions"
                key="actions"
                width={104}
                className="backroom-actions"
                render={(_, role) =>
                  pending[role.id] ? (
                    undoOrWait(role)
                  ) : (
                    <Space size={4}>
                      {canEdit ? (
                        <Button
                          type="text"
                          aria-label={`Edit ${role.name}`}
                          title="Edit"
                          icon={<Icon path={editPath} outline />}
                          onClick={() => edit(role.id)}
                        />
                      ) : null}
                      {!canDelete ? null : role.staff_count > 0 ? (
                        // Text, not only a label: it is what a touch user reads.
                        <Typography.Text
                          type="secondary"
                          className="backroom-delete-paused"
                        >
                          In use
                        </Typography.Text>
                      ) : lockedFor(role) ? (
                        <Typography.Text
                          type="secondary"
                          className="backroom-delete-paused"
                        >
                          Locked
                        </Typography.Text>
                      ) : (
                        <Button
                          type="text"
                          danger
                          aria-label={`Delete ${role.name}`}
                          title="Delete"
                          icon={<Icon path={deletePath} outline />}
                          onClick={() => remove(role)}
                        />
                      )}
                    </Space>
                  )
                }
              />
            ) : null}
          </Table>
        </div>
      )}
    </div>
  );
}
