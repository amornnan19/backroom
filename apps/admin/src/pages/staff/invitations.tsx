import { useTable } from "@refinedev/antd";
import {
  useApiUrl,
  useCustomMutation,
  useInvalidate,
  type BaseRecord,
} from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Empty,
  Grid,
  Pagination,
  Table,
  Typography,
} from "antd";
import { useEffect, useState } from "react";
import { useAccess } from "../../access";
import type { Invitation } from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  rawFieldMessage,
  tooManyRequests,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { Confirm } from "./confirm";
import { formatDate, InvitationTag, isOpen } from "./model";

const pageSize = 10;

// The second section of the staff page: every invitation, with a way to send
// one again or to take it back.
export function InvitationsSection({ reloadKey }: { reloadKey: number }) {
  const { notification } = AntdApp.useApp();
  const apiUrl = useApiUrl();
  const invalidate = useInvalidate();
  const phone = Grid.useBreakpoint().sm === false;
  const canManage = useAccess().can("staff", "create");
  const { mutateAsync: send } = useCustomMutation<BaseRecord, RequestError>();
  const [busy, setBusy] = useState<string>();
  // Why the last Resend or Revoke of an invitation was refused, under its row
  // or card until the next attempt.
  const [refused, setRefused] = useState<Record<string, string>>({});
  const setRefusal = (id: string, text: string | undefined) =>
    setRefused((all) => {
      const next = { ...all };
      if (text === undefined) {
        delete next[id];
      } else {
        next[id] = text;
      }
      return next;
    });
  const [revoking, setRevoking] = useState<Invitation>();

  const { tableProps, tableQuery, currentPage, setCurrentPage } = useTable<
    Invitation,
    RequestError
  >({
    resource: "invitations",
    // The staff table owns the address bar.
    syncWithLocation: false,
    pagination: { pageSize },
    sorters: { initial: [{ field: "created_at", order: "desc" }] },
    errorNotification: false,
    queryOptions: { retry: false },
  });

  const refresh = () =>
    void invalidate({ resource: "invitations", invalidates: ["list", "many"] });
  // The page sent an invitation: the list is read again.
  useEffect(() => {
    if (reloadKey > 0) {
      refresh();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [reloadKey]);

  const answer = tableQuery.data;
  const [kept, setKept] = useState<typeof answer>();
  if (answer && kept !== answer) {
    setKept(answer);
  }
  const failure = tableQuery.error;
  const loaded = answer ?? (failure ? kept : undefined);
  const rows = loaded?.data ?? [];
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

  function problem(error: unknown): string | undefined {
    if (!isRequestError(error)) {
      return "Try again.";
    }
    if (error.statusCode === 401) {
      return undefined; // ends the session
    }
    if (error.statusCode === 403) {
      return "You cannot manage invitations for this branch.";
    }
    if (error.statusCode === 429) {
      return tooManyRequests(error.retryAfter);
    }
    if (error.statusCode === 409) {
      refresh();
      return "This invitation is no longer open.";
    }
    if (error.statusCode === 404) {
      refresh();
      return "This invitation no longer exists.";
    }
    if (
      error.statusCode === 422 &&
      rawFieldMessage(error, "id") === "holds a permission you do not hold"
    ) {
      return "This invitation grants a permission you do not hold, so you cannot change it.";
    }
    return failureMessage(error, "Try again.");
  }

  async function resend(invitation: Invitation) {
    setBusy(invitation.id);
    setRefusal(invitation.id, undefined);
    try {
      await send({
        url: `${apiUrl}/invitations/${invitation.id}/resend`,
        method: "post",
        values: {},
        successNotification: false,
        errorNotification: false,
      });
      notification.success({
        key: `invitation-resent-${invitation.id}`,
        message: `Invitation sent again to ${invitation.email}.`,
      });
      refresh();
    } catch (error) {
      setRefusal(invitation.id, problem(error));
    } finally {
      setBusy(undefined);
    }
  }

  async function revoke(invitation: Invitation) {
    setBusy(invitation.id);
    setRefusal(invitation.id, undefined);
    try {
      await send({
        url: `${apiUrl}/invitations/${invitation.id}`,
        method: "delete",
        values: {},
        successNotification: false,
        errorNotification: false,
      });
      setRevoking(undefined);
      notification.success({
        key: `invitation-revoked-${invitation.id}`,
        message: `Invitation for ${invitation.email} revoked.`,
      });
      refresh();
    } catch (error) {
      setRevoking(undefined);
      setRefusal(invitation.id, problem(error));
    } finally {
      setBusy(undefined);
    }
  }

  function actions(invitation: Invitation) {
    if (!canManage || (!isOpen(invitation) && !refused[invitation.id])) {
      return null;
    }
    const working = busy === invitation.id;
    return (
      <div>
        {isOpen(invitation) ? (
          <div className={phone ? "backroom-card-actions" : undefined}>
            <Button
              className={phone ? "backroom-touch" : ""}
              aria-label={`Resend invitation for ${invitation.email}`}
              loading={working && revoking === undefined}
              disabled={busy !== undefined}
              onClick={() => void resend(invitation)}
            >
              Resend
            </Button>{" "}
            <Button
              danger
              className={phone ? "backroom-touch" : ""}
              aria-label={`Revoke invitation for ${invitation.email}`}
              disabled={busy !== undefined}
              onClick={() => setRevoking(invitation)}
            >
              Revoke
            </Button>
          </div>
        ) : null}
        {refused[invitation.id] ? (
          <Typography.Text
            type="danger"
            role="alert"
            style={{ display: "block", marginTop: 8 }}
          >
            {refused[invitation.id]}
          </Typography.Text>
        ) : null}
      </div>
    );
  }

  const showFailure = failure && failure.statusCode !== 401;
  const empty = (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No invitations yet."
    />
  );

  return (
    <section aria-labelledby="invitations-heading" style={{ marginTop: 32 }}>
      <Typography.Title level={3} id="invitations-heading" tabIndex={-1}>
        Invitations
      </Typography.Title>
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load invitations."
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
        rows.length === 0 ? (
          tableQuery.isFetched ? (
            empty
          ) : null
        ) : (
          <>
            <ul className="backroom-cards">
              {rows.map((invitation) => (
                <li key={invitation.id}>
                  <Card size="small" title={invitation.email}>
                    <div className="backroom-card-details">
                      <span>{invitation.name}</span>
                      <span>
                        {invitation.branch.code} ·{" "}
                        {invitation.role?.name ?? "—"}
                      </span>
                      <span>
                        <InvitationTag status={invitation.status} />
                      </span>
                      <Typography.Text type="secondary">
                        Expires{" "}
                        <time dateTime={invitation.expires_at}>
                          {formatDate(invitation.expires_at)}
                        </time>
                      </Typography.Text>
                    </div>
                    {actions(invitation)}
                  </Card>
                </li>
              ))}
            </ul>
            <div className="backroom-card-pager">
              <Pagination
                simple
                current={currentPage}
                pageSize={pageSize}
                total={loaded?.total ?? 0}
                showSizeChanger={false}
                onChange={setCurrentPage}
              />
            </div>
          </>
        )
      ) : (
        <Table<Invitation>
          {...tableProps}
          dataSource={rows}
          rowKey="id"
          loading={tableQuery.isFetching}
          locale={{ emptyText: tableQuery.isFetched ? empty : null }}
          pagination={
            tableProps.pagination === false
              ? false
              : {
                  ...tableProps.pagination,
                  total: loaded?.total ?? 0,
                  showSizeChanger: false,
                  hideOnSinglePage: true,
                }
          }
        >
          <Table.Column<Invitation> title="Email" dataIndex="email" />
          <Table.Column<Invitation> title="Name" dataIndex="name" />
          <Table.Column<Invitation>
            title="Branch"
            render={(_, invitation) => invitation.branch.code}
          />
          <Table.Column<Invitation>
            title="Role"
            render={(_, invitation) => invitation.role?.name ?? "—"}
          />
          <Table.Column<Invitation>
            title="Status"
            render={(_, invitation) => (
              <InvitationTag status={invitation.status} />
            )}
          />
          <Table.Column<Invitation>
            title="Expires"
            className="backroom-nowrap"
            render={(_, invitation) => (
              <time dateTime={invitation.expires_at}>
                {formatDate(invitation.expires_at)}
              </time>
            )}
          />
          {canManage ? (
            <Table.Column<Invitation>
              title="Actions"
              key="actions"
              className="backroom-nowrap"
              render={(_, invitation) => actions(invitation)}
            />
          ) : null}
        </Table>
      )}
      <Confirm
        open={revoking !== undefined}
        title={`Revoke the invitation for ${revoking?.email ?? ""}?`}
        description="The link in their email stops working."
        action="Revoke"
        busy={busy !== undefined}
        onCancel={() => setRevoking(undefined)}
        onConfirm={() => revoking && void revoke(revoking)}
      />
    </section>
  );
}
