import { useGetIdentity, useParsed } from "@refinedev/core";
import { Alert, Button, Result, Spin } from "antd";
import { useCallback, useEffect, useState, type ReactNode } from "react";
import { Link, Navigate, Outlet, useLocation, useParams } from "react-router";
import { useAccess } from "./access";
import type { Me, MeBranch } from "./api";
import { setActiveBranch } from "./api/http";
import { adoptCache, allowBranchRecheck } from "./providers/auth-provider";

// The active branch is the `:branch` segment of the URL, `/b/BKK/products`: a
// branch code, never an id. Everything signed-in except the profile lives
// under it. `BranchGate` turns the code into the branch the API is told about.

// The branch the user was last in, by code. A code is not a secret.
export const storageKey = "backroom.branch";

function readStored(): string | null {
  try {
    return window.localStorage.getItem(storageKey);
  } catch {
    return null;
  }
}

function writeStored(code: string) {
  try {
    window.localStorage.setItem(storageKey, code);
  } catch {
    // Storage is refused (private mode): the next visit opens the first one.
  }
}

export function sortedBranches(branches: MeBranch[]): MeBranch[] {
  return [...branches].sort((a, b) =>
    a.code < b.code ? -1 : a.code > b.code ? 1 : 0,
  );
}

// An exact code wins; otherwise the case is ignored.
export function findBranch(
  branches: MeBranch[],
  code: string,
): MeBranch | undefined {
  return (
    branches.find((branch) => branch.code === code) ??
    branches.find((branch) => branch.code.toLowerCase() === code.toLowerCase())
  );
}

// Where the user lands without a branch in the URL: the one stored, if they
// still have it, otherwise the first of theirs by code.
export function defaultBranch(branches: MeBranch[]): MeBranch | undefined {
  const stored = readStored();
  return (
    (stored === null ? undefined : findBranch(branches, stored)) ??
    sortedBranches(branches)[0]
  );
}

export function branchLabel(branch: MeBranch): string {
  return `${branch.code} — ${branch.name}`;
}

// The signed-in user, from Refine's identity query (`GET /me`).
function useMe() {
  const { data, isLoading, refetch, isFetching } = useGetIdentity<Me>();
  return { me: data, loading: isLoading, refetch, fetching: isFetching };
}

// What the shell (the header, the sider) knows about the branch: the user's
// branches, the one the URL names (when it is theirs) and the one to link to
// when the URL names none (the profile, a branch they do not have).
export function useShellBranch() {
  const { me } = useMe();
  const { params } = useParsed();
  const code = typeof params?.["branch"] === "string" ? params["branch"] : "";
  const branches = sortedBranches(me?.branches ?? []);
  const active = code === "" ? undefined : findBranch(branches, code);
  return {
    branches,
    active,
    // The URL names a branch (the user's or not).
    named: code !== "",
    fallback: active ?? defaultBranch(branches),
  };
}

// A path in the branch of the page in front of the user: `branchPath("/stock")`.
// Only for pages under `BranchGate`, where the code is already the canonical one.
export function useBranchPath() {
  const { branch = "" } = useParams();
  return useCallback((path: string) => `/b/${branch}${path}`, [branch]);
}

function Waiting() {
  return (
    <div style={{ textAlign: "center", padding: 48 }}>
      <Spin />
    </div>
  );
}

function NoBranch() {
  return (
    <Result
      status="info"
      title="Your account is not assigned to a branch."
      subTitle="Ask an owner to add you to one."
    />
  );
}

// The URL names a branch the user does not have (or that does not exist: the
// two look the same). Nothing is sent for it; their own branches are offered
// at the same place.
function NoAccess({ branches }: { branches: MeBranch[] }) {
  const { pathname } = useLocation();
  const rest = pathname.replace(/^\/b\/[^/]+/, "");
  return (
    <Result
      status="403"
      title="You do not have access to this branch."
      subTitle="Choose one of your branches:"
      extra={
        <ul style={{ listStyle: "none", margin: 0, padding: 0 }}>
          {sortedBranches(branches).map((branch) => (
            <li key={branch.id} style={{ marginBottom: 8 }}>
              <Link to={`/b/${branch.code}${rest}`}>{branchLabel(branch)}</Link>
            </li>
          ))}
        </ul>
      }
    />
  );
}

// An address from before the branch was in it (`/products`, `/`): the same
// path in the default branch, with its query.
export function LegacyRedirect() {
  const { me, loading } = useMe();
  const { pathname, search } = useLocation();
  if (!me) {
    return loading ? <Waiting /> : null;
  }
  const branch = defaultBranch(me.branches);
  if (!branch) {
    return <NoBranch />;
  }
  const rest = pathname === "/" ? "" : pathname;
  return <Navigate to={`/b/${branch.code}${rest}${search}`} replace />;
}

// The form pages (`…/new`, `…/:id/edit` of products and roles): the ones that
// stay on screen, with what was typed, when access to the branch goes (they
// are the `keep` routes of `App.tsx`).
const formRoute = /^\/b\/[^/]+\/(products|roles)\/(new|[^/]+\/edit)$/;

// Wraps the `/b/:branch` routes. The API is told about the branch only while
// a page of it is shown, and nothing under it renders unless the URL names a
// branch of the user's.
export function BranchGate() {
  const { me, loading, refetch, fetching } = useMe();
  const { branch: code = "" } = useParams();
  const { pathname, search } = useLocation();
  // The last branch resolved for this path, for a form page that is open
  // when the branch stops being the user's.
  const [resolved, setResolved] = useState<{ at: string; branch: MeBranch }>();

  if (!me) {
    return loading ? (
      <Waiting />
    ) : (
      <Result
        status="warning"
        title="Cannot reach the server"
        subTitle="Try again in a moment."
        extra={
          <Button type="primary" loading={fetching} onClick={() => refetch()}>
            Retry
          </Button>
        }
      />
    );
  }
  const branch = findBranch(me.branches, code);
  if (!branch && formRoute.test(pathname) && resolved?.at === pathname) {
    return (
      <ActiveBranch
        branch={resolved.branch}
        notice="Your access to this branch changed. What you entered is kept until you leave this page."
      />
    );
  }
  if (me.branches.length === 0) {
    return <NoBranch />;
  }
  if (!branch) {
    return <NoAccess branches={me.branches} />;
  }
  if (resolved?.at !== pathname || resolved.branch.id !== branch.id) {
    setResolved({ at: pathname, branch });
  }
  if (branch.code !== code) {
    // Another casing of the code: the canonical one is the address.
    const canonical = pathname.replace(/^\/b\/[^/]+/, `/b/${branch.code}`);
    return <Navigate to={`${canonical}${search}`} replace />;
  }
  return <ActiveBranch branch={branch} />;
}

function ActiveBranch({
  branch,
  notice,
}: {
  branch: MeBranch;
  notice?: string;
}) {
  const { id, code } = branch;
  // During render, before the children are: a child's query starts in its own
  // effect, which runs before this component's, and must already carry the
  // branch of the page it is on.
  setActiveBranch(id);
  // The cache is emptied, in the same render, when it holds another branch's
  // rows (the switcher, back and forward, coming from the profile). Emptying
  // it notifies its subscribers later, never from inside this render.
  adoptCache(id);
  // The branch's permissions start loading with the page, not with the first
  // thing that asks.
  useAccess();

  useEffect(() => {
    // Again here: after a strict-mode remount nothing renders in between.
    setActiveBranch(id);
    allowBranchRecheck();
    writeStored(code);
  }, [id, code]);

  // One re-read of the user's branches per page, not per branch: a second
  // refusal on another page of the same branch is checked again.
  const { pathname } = useLocation();
  useEffect(() => {
    allowBranchRecheck();
  }, [pathname]);

  // `key`: the pages are mounted afresh for another branch. A page that stayed
  // mounted would hold on to its previous rows while the new ones load
  // (`keepPreviousData`), under the new branch's name.
  // The same tree with or without the notice, or the page would mount again.
  return (
    <>
      {notice ? (
        <Alert
          type="warning"
          showIcon
          message={notice}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Outlet key={id} />
    </>
  );
}

// A page outside any branch (the profile): requests it sends carry none.
export function OutsideBranch({ children }: { children: ReactNode }) {
  setActiveBranch(undefined);
  return children;
}
