import { useMenu } from "@refinedev/core";
import { useQuery } from "@tanstack/react-query";
import { Button, Grid, Result, Spin } from "antd";
import { useNavigate } from "react-router";
import { useShellBranch } from "./branch";
import { Icon, lockPath } from "./icons";
import {
  allowed,
  fetchPermissions,
  permissionsKey,
} from "./providers/access-control";

// What the signed-in user may do in the branch on screen, from the one cached
// `GET /auth/permissions` result of that branch (see
// `providers/access-control.ts`). Until it has arrived nothing is allowed and
// `status` says so: a page shows a placeholder, a control is absent.
export function useAccess() {
  const { active, named, fallback } = useShellBranch();
  // The branch of the page; on a page outside any branch (the profile) the one
  // its links lead to. A branch in the URL that is not the user's gets
  // nothing asked for it.
  const branchId = active?.id ?? (named ? undefined : fallback?.id);
  const query = useQuery({
    queryKey: permissionsKey(branchId ?? ""),
    queryFn: () => fetchPermissions(branchId ?? ""),
    enabled: branchId !== undefined,
    staleTime: Infinity,
    retry: false,
    // The client keeps the previous key's data while a new one loads; another
    // branch's permissions are never shown for this one.
    placeholderData: () => undefined,
  });
  // Only this branch's own answer counts.
  const held =
    branchId !== undefined &&
    query.data !== undefined &&
    !query.isPlaceholderData &&
    query.data.branch_id === branchId
      ? query.data
      : undefined;
  const status: "loading" | "failed" | "ready" = held
    ? "ready"
    : query.isError
      ? "failed"
      : "loading";
  return {
    status,
    can: (resource: string, action: string) =>
      held !== undefined && allowed(held, resource, action),
    retry: () => {
      void query.refetch();
    },
    fetching: query.isFetching,
  };
}

// The sider's items the user may list (the dashboard: show), in the branch of
// the page; none until the permissions are known.
export function useNavItems() {
  const { fallback } = useShellBranch();
  const { menuItems } = useMenu({
    meta: fallback ? { branch: fallback.code } : {},
  });
  const { can, status } = useAccess();
  return status === "ready"
    ? menuItems.filter((item) => can(item.name, "list"))
    : [];
}

// Shown in the page area while the permissions load: neither the page nor the
// refusal.
export function PermissionsPending() {
  return (
    <div
      role="status"
      aria-label="Loading permissions"
      style={{ textAlign: "center", padding: 48 }}
    >
      <Spin />
    </div>
  );
}

export function PermissionsFailed({
  retry,
  fetching,
}: {
  retry: () => void;
  fetching: boolean;
}) {
  return (
    <Result
      status="warning"
      title="Could not load your permissions."
      extra={
        <Button type="primary" loading={fetching} onClick={retry}>
          Retry
        </Button>
      }
    />
  );
}

// The one page for a screen the user may not use, the same everywhere. A
// small lock stands for the status, not the large 403 illustration.
export function NoPermission() {
  const first = useNavItems()[0];
  const navigate = useNavigate();
  const phone = Grid.useBreakpoint().sm === false;
  const mark = (
    <span style={{ fontSize: 32 }}>
      <Icon path={lockPath} outline />
    </span>
  );
  if (!first) {
    return (
      <Result
        icon={mark}
        title="You do not have permission to see anything in this branch."
      />
    );
  }
  return (
    <Result
      icon={mark}
      title="You do not have permission to see this page."
      subTitle="Ask an owner if you need access."
      extra={
        <Button
          type="primary"
          className={phone ? "backroom-touch" : ""}
          onClick={() => navigate(first.route ?? "")}
        >
          Go to {first.label}
        </Button>
      }
    />
  );
}
