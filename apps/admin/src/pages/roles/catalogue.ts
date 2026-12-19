import type { PermissionResource } from "../../api";

// The columns of the matrix: the five standard actions. Any other action of a
// resource is "Other".
export const standardActions = [
  "list",
  "show",
  "create",
  "edit",
  "delete",
] as const;

const capitalised = (text: string) =>
  text.charAt(0).toUpperCase() + text.slice(1);

// "purchase-orders" -> "Purchase orders", "view_cost" -> "View cost".
export function resourceLabel(resource: string): string {
  return capitalised(resource.replace(/[-_]/g, " "));
}

export function actionLabel(action: string): string {
  return capitalised(action.replace(/[-_]/g, " "));
}

export function permissionOf(resource: string, action: string): string {
  return `${resource}:${action}`;
}

export function otherActions(resource: PermissionResource): string[] {
  return resource.actions.filter(
    (action) => !(standardActions as readonly string[]).includes(action),
  );
}

export function allPermissions(catalogue: PermissionResource[]): string[] {
  return catalogue.flatMap((resource) =>
    resource.actions.map((action) => permissionOf(resource.resource, action)),
  );
}

// What a role is sent with: sorted, without duplicates.
export function sortedList(selected: Iterable<string>): string[] {
  return [...new Set(selected)].sort();
}

export function sameSet(a: Set<string>, b: Set<string>): boolean {
  return a.size === b.size && [...a].every((item) => b.has(item));
}
