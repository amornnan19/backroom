import { useApiUrl, useCustom, type BaseRecord } from "@refinedev/core";
import { useMemo } from "react";
import type { PermissionResource } from "../../api";
import type { RequestError } from "../../api/http";

// What the matrix needs, read afresh each time an editor opens: the catalogue,
// and the permissions the user holds over global data (roles are global), the
// only ones they can give to a role.
export function useMatrixData() {
  const apiUrl = useApiUrl();
  const catalogue = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/permissions`,
    method: "get",
    queryOptions: { retry: false, gcTime: 0, staleTime: 0 },
    errorNotification: false,
  });
  const mine = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/auth/permissions`,
    method: "get",
    queryOptions: { retry: false, gcTime: 0, staleTime: 0 },
    errorNotification: false,
  });
  const resources = catalogue.query.data?.data as unknown as
    PermissionResource[] | undefined;
  const global = (
    mine.query.data?.data as unknown as
      { global_permissions: string[] } | undefined
  )?.global_permissions;
  const failure = catalogue.query.error ?? mine.query.error ?? undefined;
  const held = useMemo(() => new Set(global ?? []), [global]);
  return {
    catalogue: resources,
    held: global === undefined ? undefined : held,
    loading: catalogue.query.isLoading || mine.query.isLoading,
    failure,
    retry: () => {
      void catalogue.query.refetch();
      void mine.query.refetch();
    },
  };
}

// The size of the catalogue, for "<n> of <total>" in the list (0 until read).
export function useCatalogue() {
  const apiUrl = useApiUrl();
  const { query } = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/permissions`,
    method: "get",
    queryOptions: { retry: false },
    errorNotification: false,
  });
  const resources = query.data?.data as unknown as
    PermissionResource[] | undefined;
  return {
    resources,
    size: (resources ?? []).reduce((n, r) => n + r.actions.length, 0),
  };
}

// The permissions the user holds over global data, for a list that locks what
// they may not change. Undefined until read (and when the read fails: the
// server refuses what the user may not do either way).
export function useHeldPermissions(): Set<string> | undefined {
  const apiUrl = useApiUrl();
  const { query } = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/auth/permissions`,
    method: "get",
    queryOptions: { retry: false },
    errorNotification: false,
  });
  const global = (
    query.data?.data as unknown as { global_permissions: string[] } | undefined
  )?.global_permissions;
  return useMemo(() => (global ? new Set(global) : undefined), [global]);
}
