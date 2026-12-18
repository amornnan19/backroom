import type { CrudSort } from "@refinedev/core";

// What Ant Design reports for a clicked sort header: with several sorted
// columns, an array of them, in column order and the one just clicked last.
export type TableSorter = {
  order?: "ascend" | "descend" | null;
  field?: unknown;
  columnKey?: unknown;
};

const labels: Record<string, string> = {
  sku: "SKU",
  name: "Name",
  "category.name": "Category",
  status: "Status",
  price: "Price",
  updated_at: "Updated",
};

// The sorters after a header was clicked. Ant Design lists them in column
// order, which would turn "Price, then Name" into "Name, then Price"; the
// order the user built them in is kept: a column that is still sorted keeps
// its place (and takes the direction Ant Design reports), a column that is no
// longer sorted drops out, and a newly sorted one goes last. The order the
// page opens with (`defaults`) was not chosen by the user, so a column clicked
// while it is the only one replaces it, instead of being sorted within it.
export function mergeSorters(
  current: CrudSort[],
  reported: TableSorter | TableSorter[],
  defaults: CrudSort[] = [],
): CrudSort[] {
  const direction = new Map<string, "asc" | "desc">();
  for (const item of Array.isArray(reported) ? reported : [reported]) {
    const key = item.columnKey ?? item.field;
    if (item.order && typeof key === "string") {
      direction.set(key, item.order === "descend" ? "desc" : "asc");
    }
  }
  const added = [...direction]
    .filter(([field]) => !current.some((sorter) => sorter.field === field))
    .map(([field, order]) => ({ field, order }));
  const untouched =
    current.length === defaults.length &&
    current.every(
      (sorter, i) =>
        sorter.field === defaults[i]?.field &&
        sorter.order === defaults[i]?.order,
    );
  const kept =
    untouched && added.length > 0
      ? []
      : current.flatMap((sorter) => {
          const order = direction.get(sorter.field);
          return order ? [{ field: sorter.field, order }] : [];
        });
  return [...kept, ...added];
}

// "Status ascending, then Price descending".
export function sortSummary(sorters: CrudSort[]): string {
  return `Sorted by ${sorters
    .map(
      (sorter) =>
        `${labels[sorter.field] ?? sorter.field} ${sorter.order === "desc" ? "descending" : "ascending"}`,
    )
    .join(", then ")}`;
}
