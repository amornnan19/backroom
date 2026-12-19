import type { AccessControlProvider } from "@refinedev/core";
import type { QueryClient } from "@tanstack/react-query";
import * as authApi from "../api/auth";
import { getActiveBranch } from "../api/http";
import type { Permissions } from "../api";

// Who may do what, answered from one `GET /auth/permissions` result per
// branch, cached in the app's query client under ["permissions", <branch id>].
// `auth-provider.ts` empties it with the rest of the cache when the session
// ends or the branch changes, and reads it again after a 403 `forbidden`.

export const permissionsRoot = ["permissions"] as const;

export function permissionsKey(branchId: string) {
  return [...permissionsRoot, branchId] as const;
}

export async function fetchPermissions(branchId: string): Promise<Permissions> {
  const { data } = await authApi.getPermissions(branchId);
  return data;
}

// A Refine resource name and the permission resource it is held under. A
// global resource (the API's own rule) reads `global_permissions`, the union
// over every branch of the user; a branch one reads `permissions`, the role in
// the active branch.
const resources: Record<
  string,
  { permission: string; scope: "branch" | "global" }
> = {
  dashboard: { permission: "dashboard", scope: "branch" },
  "stock-levels": { permission: "stock", scope: "branch" },
  "stock-movements": { permission: "stock", scope: "branch" },
  stock: { permission: "stock", scope: "branch" },
  products: { permission: "products", scope: "global" },
  categories: { permission: "categories", scope: "global" },
  suppliers: { permission: "suppliers", scope: "global" },
  uploads: { permission: "uploads", scope: "global" },
  roles: { permission: "roles", scope: "global" },
  staff: { permission: "staff", scope: "global" },
};

// Whether the permissions grant `action` on `resource`. The actions are
// `list`, `show`, `create`, `edit` and `delete`, and named ones (`view_cost`,
// `adjust`) as they are. An unknown resource or action is not allowed.
export function allowed(
  held: Permissions,
  resource: string | undefined,
  action: string,
): boolean {
  const known = resource === undefined ? undefined : resources[resource];
  if (!known) {
    return false;
  }
  // The dashboard has one permission, `show`; Refine asks for its `list`.
  const name =
    known.permission === "dashboard" && action === "list" ? "show" : action;
  const list =
    known.scope === "global" ? held.global_permissions : held.permissions;
  return list.includes(`${known.permission}:${name}`);
}

// Refine's own `useCan` answers are not kept: a cached answer must not
// outlive a branch switch.
export function createAccessControlProvider(
  client: QueryClient,
): AccessControlProvider {
  return {
    async can({ resource, action }) {
      const branch = getActiveBranch();
      if (branch === undefined) {
        return { can: false };
      }
      try {
        const held = await client.fetchQuery({
          queryKey: permissionsKey(branch),
          queryFn: () => fetchPermissions(branch),
          staleTime: Infinity,
        });
        return {
          can: held.branch_id === branch && allowed(held, resource, action),
        };
      } catch {
        return { can: false };
      }
    },
    options: {
      buttons: { enableAccessControl: true, hideIfUnauthorized: true },
      queryOptions: { staleTime: 0, gcTime: 0 },
    },
  };
}
