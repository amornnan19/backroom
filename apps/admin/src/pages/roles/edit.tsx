import { useOne } from "@refinedev/core";
import { Alert, App as AntdApp, Button, Card, Result, Skeleton } from "antd";
import { useState } from "react";
import { Link, useParams } from "react-router";
import type { Role } from "../../api";
import {
  failureMessage,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { RoleEditor } from "./editor";

export function RoleEditPage() {
  const { id = "" } = useParams();
  const branchPath = useBranchPath();
  const { notification } = AntdApp.useApp();
  const { query } = useOne<Role, RequestError>({
    resource: "roles",
    id,
    // Read afresh each time the page opens: the `version` it holds must be
    // the server's, not a cached copy's.
    queryOptions: { retry: false, gcTime: 0, enabled: id !== "" },
    errorNotification: false,
  });
  // Bumped when the user chooses to reload: the editor starts over.
  const [generation, setGeneration] = useState(0);
  const [gone, setGone] = useState(false);
  const role = query.data?.data;
  const failure = query.error;

  // Resolves `true` when the answer was a 401: the session has ended.
  async function reload(): Promise<boolean> {
    const fresh = await query.refetch();
    if (!fresh.isError) {
      setGeneration((n) => n + 1);
      return false;
    }
    if (fresh.error?.statusCode === 401) {
      return true;
    }
    if (fresh.error?.statusCode === 404) {
      setGone(true);
      return false;
    }
    notification.error({
      key: "role-error",
      message: failureMessage(
        fresh.error ?? { statusCode: 0, message: "Network error" },
        "Could not reload the role. Try again.",
      ),
    });
    return false;
  }

  if (gone || (!role && failure?.statusCode === 404)) {
    return (
      <Result
        status="404"
        title="This role no longer exists."
        extra={<Link to={branchPath("/roles")}>Back to roles</Link>}
      />
    );
  }
  if (role) {
    return (
      <RoleEditor
        key={`${role.id}-${generation}`}
        role={role}
        reload={reload}
      />
    );
  }
  if (failure?.statusCode === 403) {
    return (
      <Result status="403" title="You do not have permission to see roles." />
    );
  }
  if (failure && failure.statusCode !== 401) {
    return (
      <Alert
        type="error"
        showIcon
        message={
          isUnreachable(failure) ? unreachableText : "Could not load this role."
        }
        action={
          <Button size="small" onClick={() => void query.refetch()}>
            Retry
          </Button>
        }
      />
    );
  }
  return (
    <div style={{ maxWidth: 1100 }} aria-busy="true">
      <Card>
        <Skeleton active paragraph={{ rows: 8 }} />
      </Card>
    </div>
  );
}
