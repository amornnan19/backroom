import { useIsAuthenticated, useParsed } from "@refinedev/core";
import { Alert, Button, Result, Spin } from "antd";
import { useEffect, useState, type ReactNode } from "react";
import { Navigate, useLocation, useNavigate } from "react-router";
import {
  NoPermission,
  PermissionsFailed,
  PermissionsPending,
  useAccess,
  useNavItems,
} from "./access";
import { readTo } from "./providers/auth-provider";

// Two guards on Refine's session check. Neither renders a spinner in place of
// children that are already on screen: a check that runs again (Refine
// invalidates it after every sign-in attempt) must not unmount a page, or the
// user loses what was typed.

function Checking() {
  return <Spin fullscreen />;
}

// Signed out: go to the login page and come back to this path afterwards.
function RedirectToLogin() {
  const { pathname, search } = useLocation();
  const navigate = useNavigate();

  useEffect(() => {
    // After a navigation the router can render the old page once more; it
    // must not redirect from a location the browser has already left (a
    // sign-out that sent the user to `/login?reason=expired`, for one).
    if (
      `${window.location.pathname}${window.location.search}` !==
      `${pathname}${search}`
    ) {
      return;
    }
    navigate(`/login?to=${encodeURIComponent(`${pathname}${search}`)}`, {
      replace: true,
    });
  }, [navigate, pathname, search]);

  return null;
}

export function RequireAuth({ children }: { children: ReactNode }) {
  const { data, isLoading, isFetching, refetch } = useIsAuthenticated();

  if (data?.authenticated) {
    return children;
  }
  if (isLoading) {
    return <Checking />;
  }
  // The check could not tell: the session may well be alive, so do not send
  // the user to sign in again.
  if (!data || (data.error && !data.logout)) {
    return (
      <Result
        status="warning"
        title="Cannot reach the server"
        subTitle="Your session is still active. Try again in a moment."
        extra={
          <Button type="primary" loading={isFetching} onClick={() => refetch()}>
            Retry
          </Button>
        }
      />
    );
  }
  // A signed-out answer from before the sign-in being checked again.
  return isFetching ? <Checking /> : <RedirectToLogin />;
}

export function RequireGuest({ children }: { children: ReactNode }) {
  const { data, isLoading, isFetching } = useIsAuthenticated();
  const { params } = useParsed();
  const { search } = useLocation();

  if (isLoading) {
    return <Checking />;
  }
  if (data?.authenticated && !isFetching) {
    // Signed in: on to where the user was going, if the URL says so safely.
    return <Navigate to={readTo(params?.to, search).path ?? "/"} replace />;
  }
  return children;
}

// A page of a branch that needs one permission. Nothing of the page renders
// until the permissions are known; if they cannot be read the page area says
// so with a Retry, and if they are read and do not grant it, the shared
// refusal.
//
// `keep` is for a form page (`…/new`, `…/:id/edit`): once it has been allowed
// for this path it stays on screen, whatever the permissions become, until
// the user leaves the path, so what was typed is not thrown away. `keep` says
// what the user can no longer do, to finish "You can no longer …". The tree
// is the same in both states, or React would mount the page again.
export function RequirePermission({
  resource,
  action,
  keep,
  children,
}: {
  resource: string;
  action: string;
  keep?: string;
  children: ReactNode;
}) {
  const access = useAccess();
  const { pathname } = useLocation();
  const allowedNow = access.status === "ready" && access.can(resource, action);
  // The path access was last granted for; forgotten once another path is
  // shown that is not allowed, so coming back is a fresh decision.
  const [grantedFor, setGrantedFor] = useState<string>();
  if (allowedNow && grantedFor !== pathname) {
    setGrantedFor(pathname);
  } else if (
    !allowedNow &&
    grantedFor !== undefined &&
    grantedFor !== pathname
  ) {
    setGrantedFor(undefined);
  }

  if (keep !== undefined && (allowedNow || grantedFor === pathname)) {
    // Only a permissions answer that says no is "changed": while they are
    // out of reach (the branch is gone) the branch gate has its own notice.
    const notice =
      !allowedNow && access.status === "ready" ? (
        <Alert
          type="warning"
          showIcon
          message="Your permissions changed."
          description={`You can no longer ${keep}. What you entered is kept until you leave this page.`}
          style={{ marginBottom: 16 }}
        />
      ) : null;
    return (
      <>
        {notice}
        {children}
      </>
    );
  }
  if (access.status === "loading") {
    return <PermissionsPending />;
  }
  if (access.status === "failed") {
    return (
      <PermissionsFailed retry={access.retry} fetching={access.fetching} />
    );
  }
  return allowedNow ? children : <NoPermission />;
}

// `/b/<code>`: the dashboard, or, for a user who may not see it, the first
// page of the sider they may.
export function Landing({ children }: { children: ReactNode }) {
  const access = useAccess();
  const first = useNavItems()[0];
  if (access.status === "loading") {
    return <PermissionsPending />;
  }
  if (access.status === "failed") {
    return (
      <PermissionsFailed retry={access.retry} fetching={access.fetching} />
    );
  }
  if (access.can("dashboard", "show")) {
    return children;
  }
  return first?.route ? (
    <Navigate to={first.route} replace />
  ) : (
    <NoPermission />
  );
}
