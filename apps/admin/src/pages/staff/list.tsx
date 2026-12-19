import { getDefaultSortOrder, useTable } from "@refinedev/antd";
import { useList, type CrudFilters } from "@refinedev/core";
import {
  Alert,
  Button,
  Card,
  Empty,
  Grid,
  Input,
  Pagination,
  Select,
  Space,
  Spin,
  Table,
  Tag,
  Typography,
} from "antd";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import { useAccess } from "../../access";
import type { Invitation, StaffMember } from "../../api";
import {
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { editPath, Icon, plusPath, searchPath } from "../../icons";
import { InvitationsSection } from "./invitations";
import { InviteModal } from "./invite-modal";
import { ActiveTag, assignmentLabel, formatDate } from "./model";

const searchDelayMs = 300;
const pageSizes = [10, 20, 50, 100];

function total(n: number): string {
  return n === 1 ? "1 person" : `${n} people`;
}

type Status = "active" | "inactive";

function buildFilters(query: string, status: Status | undefined): CrudFilters {
  const filters: CrudFilters = [];
  if (query !== "") {
    filters.push({
      operator: "or",
      value: [
        { field: "name", operator: "contains", value: query },
        { field: "email", operator: "contains", value: query },
      ],
    });
  }
  if (status) {
    filters.push({
      field: "is_active",
      operator: "eq",
      value: status === "active",
    });
  }
  return filters;
}

// What the URL says the search and the status are.
function readFilters(filters: CrudFilters): { query: string; status?: Status } {
  let query = "";
  let status: Status | undefined;
  for (const filter of filters) {
    if ("field" in filter && filter.field === "is_active") {
      status =
        filter.value === true || filter.value === "true"
          ? "active"
          : "inactive";
    } else if (filter.operator === "or" && Array.isArray(filter.value)) {
      const first = filter.value[0];
      if (first && "value" in first && typeof first.value === "string") {
        query = first.value;
      }
    }
  }
  return status ? { query, status } : { query };
}

export function StaffListPage() {
  const phone = Grid.useBreakpoint().sm === false;
  const branchPath = useBranchPath();
  const navigate = useNavigate();
  const { can } = useAccess();
  const canCreate = can("staff", "create");
  const canEdit = can("staff", "edit");
  const [inviting, setInviting] = useState(false);
  const [sent, setSent] = useState(0);

  const {
    tableProps,
    tableQuery,
    filters,
    setFilters,
    sorters,
    setCurrentPage,
    currentPage,
    pageSize,
    setPageSize,
  } = useTable<StaffMember, RequestError>({
    resource: "staff",
    syncWithLocation: true,
    pagination: { pageSize: 20 },
    sorters: { initial: [{ field: "name", order: "asc" }] },
    filters: { defaultBehavior: "replace" },
    errorNotification: false,
    queryOptions: { retry: false },
  });

  // How many invitations wait for an answer, for the line above the cards on a
  // phone (the section itself is far below them).
  const { result: waiting } = useList<Invitation, RequestError>({
    resource: "invitations",
    pagination: { currentPage: 1, pageSize: 1 },
    filters: [{ field: "status", operator: "eq", value: "pending" }],
    queryOptions: { retry: false, enabled: phone },
    errorNotification: false,
  });
  const waitingCount = waiting?.total ?? 0;
  function showInvitations() {
    const heading = document.getElementById("invitations-heading");
    heading?.scrollIntoView?.({ block: "start" });
    heading?.focus();
  }

  const applied = readFilters(filters);
  const [text, setText] = useState(applied.query);
  const searchTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(searchTimer.current), []);

  function search(query: string, status: Status | undefined) {
    clearTimeout(searchTimer.current);
    setFilters(buildFilters(query.trim(), status), "replace");
    setCurrentPage(1);
  }
  function typed(value: string) {
    setText(value);
    clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(
      () => search(value, applied.status),
      searchDelayMs,
    );
  }

  const answer = tableQuery.data;
  const [kept, setKept] = useState<typeof answer>();
  if (answer && kept !== answer) {
    setKept(answer);
  }
  const failure = tableQuery.error;
  const loaded = answer ?? (failure ? kept : undefined);
  const rows = loaded?.data ?? [];
  const count = loaded?.total ?? 0;

  // A page past the end: go to the last page that has rows.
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

  const searching = applied.query !== "" || applied.status !== undefined;
  const showFailure = failure && failure.statusCode !== 401;
  const emptyText = !tableQuery.isFetched ? null : searching ? (
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No staff match.">
      <Button
        type="link"
        onClick={() => {
          setText("");
          search("", undefined);
        }}
      >
        Clear search
      </Button>
    </Empty>
  ) : (
    <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="No staff yet." />
  );

  const editLink = (member: StaffMember) =>
    canEdit ? (
      <Button
        type={phone ? "default" : "text"}
        className={phone ? "backroom-touch" : ""}
        aria-label={`Edit ${member.name}`}
        title="Edit"
        icon={<Icon path={editPath} outline />}
        onClick={() => navigate(branchPath(`/staff/${member.id}/edit`))}
      >
        {phone ? "Edit" : null}
      </Button>
    ) : null;

  const branchTags = (member: StaffMember) =>
    member.branches.length === 0 ? (
      <Typography.Text type="secondary">None</Typography.Text>
    ) : (
      <Space size={[4, 4]} wrap>
        {member.branches.map((a) => (
          <Tag key={a.branch.id}>{assignmentLabel(a)}</Tag>
        ))}
      </Space>
    );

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
          Staff
        </Typography.Title>
        {canCreate ? (
          <Button
            type="primary"
            className="backroom-touch"
            icon={<Icon path={plusPath} />}
            onClick={() => setInviting(true)}
          >
            Invite staff
          </Button>
        ) : null}
      </div>
      <div
        style={{ display: "flex", flexWrap: "wrap", gap: 12, margin: "16px 0" }}
      >
        <Input
          allowClear
          value={text}
          placeholder="Search by name or email"
          aria-label="Search by name or email"
          prefix={<Icon path={searchPath} />}
          style={{ maxWidth: 360 }}
          onChange={(event) => typed(event.target.value)}
          onPressEnter={() => search(text, applied.status)}
        />
        <Select<Status>
          allowClear
          placeholder="Status"
          aria-label="Status"
          value={applied.status ?? null}
          style={{ minWidth: 140 }}
          options={[
            { value: "active", label: "Active" },
            { value: "inactive", label: "Inactive" },
          ]}
          onChange={(value) => search(text, value)}
        />
      </div>
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load staff."
          }
          action={
            <Button
              className="backroom-touch"
              onClick={() => void tableQuery.refetch()}
            >
              Retry
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {phone ? (
        <Spin spinning={tableQuery.isFetching}>
          {waitingCount > 0 ? (
            <Button
              type="link"
              className="backroom-touch"
              style={{ paddingInline: 0 }}
              onClick={showInvitations}
            >
              {waitingCount === 1
                ? "1 pending invitation"
                : `${waitingCount} pending invitations`}
            </Button>
          ) : null}
          {rows.length === 0 ? (
            emptyText
          ) : (
            <ul className="backroom-cards">
              {rows.map((member) => (
                <li key={member.id}>
                  <Card size="small" title={member.name}>
                    <div className="backroom-card-details">
                      <span>{member.email}</span>
                      {branchTags(member)}
                      <span>
                        <ActiveTag active={member.is_active} />
                      </span>
                      <Typography.Text type="secondary">
                        Updated{" "}
                        <time dateTime={member.updated_at}>
                          {formatDate(member.updated_at)}
                        </time>
                      </Typography.Text>
                    </div>
                    <div className="backroom-card-actions">
                      {editLink(member)}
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
        <Table<StaffMember>
          {...tableProps}
          dataSource={rows}
          rowKey="id"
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
          <Table.Column<StaffMember>
            title="Name"
            dataIndex="name"
            sorter
            sortDirections={["ascend", "descend"]}
            sortOrder={getDefaultSortOrder("name", sorters) ?? null}
          />
          <Table.Column<StaffMember>
            title="Email"
            dataIndex="email"
            sorter
            sortDirections={["ascend", "descend"]}
            sortOrder={getDefaultSortOrder("email", sorters) ?? null}
          />
          <Table.Column<StaffMember>
            title="Branches"
            render={(_, member) => branchTags(member)}
          />
          <Table.Column<StaffMember>
            title="Status"
            render={(_, member) => <ActiveTag active={member.is_active} />}
          />
          <Table.Column<StaffMember>
            title="Updated"
            dataIndex="updated_at"
            className="backroom-nowrap"
            sorter
            sortDirections={["ascend", "descend"]}
            sortOrder={getDefaultSortOrder("updated_at", sorters) ?? null}
            render={(value: string) => (
              <time dateTime={value}>{formatDate(value)}</time>
            )}
          />
          {canEdit ? (
            <Table.Column<StaffMember>
              title="Actions"
              key="actions"
              width={104}
              className="backroom-actions"
              render={(_, member) => editLink(member)}
            />
          ) : null}
        </Table>
      )}
      <InvitationsSection reloadKey={sent} />
      {canCreate ? (
        <InviteModal
          open={inviting}
          onClose={() => setInviting(false)}
          onSent={() => setSent((n) => n + 1)}
        />
      ) : null}
    </div>
  );
}
