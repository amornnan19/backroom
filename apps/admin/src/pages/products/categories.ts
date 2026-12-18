import { useApiUrl, useCustom, type BaseRecord } from "@refinedev/core";
import { useMemo } from "react";
import type { CategoryNode } from "../../api";
import type { RequestError } from "../../api/http";

// The category tree for a picker: one request for the whole tree, as the
// categories screen reads it (`GET /categories/tree`).

export type TreeOption = {
  value: string;
  title: string;
  children: TreeOption[];
};

export type CategoryChoices = {
  options: TreeOption[];
  // The name of a category, `undefined` while the tree is loading or when the
  // category is not in it.
  nameOf: (id: string) => string | undefined;
  loading: boolean;
  failure: RequestError | undefined;
  reload: () => void;
};

function toOptions(nodes: CategoryNode[]): TreeOption[] {
  return nodes.map((node) => ({
    value: node.id,
    title: node.name,
    children: toOptions(node.children),
  }));
}

function names(nodes: CategoryNode[], into: Map<string, string>) {
  for (const node of nodes) {
    into.set(node.id, node.name);
    names(node.children, into);
  }
  return into;
}

export function useCategoryChoices(): CategoryChoices {
  const apiUrl = useApiUrl();
  const { query } = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/categories/tree`,
    method: "get",
    queryOptions: { retry: false },
    errorNotification: false,
  });
  const roots = query.data?.data as unknown as CategoryNode[] | undefined;
  return useMemo(() => {
    const byId = names(roots ?? [], new Map());
    return {
      options: toOptions(roots ?? []),
      nameOf: (id) => byId.get(id),
      loading: query.isLoading,
      failure: query.error ?? undefined,
      reload: () => void query.refetch(),
    };
  }, [roots, query]);
}
