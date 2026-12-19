import { useOne } from "@refinedev/core";
import { Alert, App as AntdApp, Button, Card, Result, Skeleton } from "antd";
import { useState } from "react";
import { Link, useParams } from "react-router";
import type { StaffMember } from "../../api";
import {
  failureMessage,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { StaffEditor } from "./editor";

export function StaffEditPage() {
  const { id = "" } = useParams();
  const branchPath = useBranchPath();
  const { notification } = AntdApp.useApp();
  const { query } = useOne<StaffMember, RequestError>({
    resource: "staff",
    id,
    // Read afresh each time the page opens: the `version` it holds must be
    // the server's, not a cached copy's.
    queryOptions: { retry: false, gcTime: 0, enabled: id !== "" },
    errorNotification: false,
  });
  // Bumped when the user chooses to reload: the editor starts over.
  const [generation, setGeneration] = useState(0);
  const [gone, setGone] = useState(false);
  const member = query.data?.data;
  const failure = query.error;

  async function reload() {
    const fresh = await query.refetch();
    if (!fresh.isError) {
      setGeneration((n) => n + 1);
      return;
    }
    if (fresh.error?.statusCode === 404) {
      setGone(true);
      return;
    }
    if (fresh.error?.statusCode !== 401) {
      notification.error({
        key: "staff-error",
        message: failureMessage(
          fresh.error ?? { statusCode: 0, message: "Network error" },
          "Could not reload this person. Try again.",
        ),
      });
    }
  }

  if (gone || (!member && failure?.statusCode === 404)) {
    return (
      <Result
        status="404"
        title="This person no longer exists."
        extra={<Link to={branchPath("/staff")}>Back to staff</Link>}
      />
    );
  }
  if (member) {
    return (
      <StaffEditor
        key={`${member.id}-${generation}`}
        member={member}
        reload={reload}
      />
    );
  }
  if (failure?.statusCode === 403) {
    return (
      <Result status="403" title="You do not have permission to see staff." />
    );
  }
  if (failure && failure.statusCode !== 401) {
    return (
      <Alert
        type="error"
        showIcon
        message={
          isUnreachable(failure)
            ? unreachableText
            : "Could not load this person."
        }
        action={
          <Button
            className="backroom-touch"
            onClick={() => void query.refetch()}
          >
            Retry
          </Button>
        }
      />
    );
  }
  return (
    <div style={{ maxWidth: 900 }} aria-busy="true">
      <Card>
        <Skeleton active paragraph={{ rows: 6 }} />
      </Card>
    </div>
  );
}
