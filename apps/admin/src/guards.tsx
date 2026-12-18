import { useIsAuthenticated, useParsed } from "@refinedev/core";
import { Button, Result, Spin } from "antd";
import { useEffect, type ReactNode } from "react";
import { Navigate, useLocation, useNavigate } from "react-router";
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
