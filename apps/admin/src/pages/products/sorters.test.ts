import { describe, expect, it } from "vitest";
import { mergeSorters, sortSummary } from "./sorters";

const asc = (columnKey: string) => ({ columnKey, order: "ascend" as const });
const desc = (columnKey: string) => ({ columnKey, order: "descend" as const });

describe("mergeSorters", () => {
  it("keeps the order the user chose, whatever order the table reports", () => {
    const current = [
      { field: "price", order: "asc" as const },
      { field: "name", order: "asc" as const },
    ];
    // The table lists columns in column order, the clicked one last.
    expect(
      mergeSorters(current, [asc("name"), asc("price"), asc("status")]),
    ).toEqual([
      { field: "price", order: "asc" },
      { field: "name", order: "asc" },
      { field: "status", order: "asc" },
    ]);
  });

  it("takes the direction the table reports, in the same place", () => {
    const current = [
      { field: "price", order: "asc" as const },
      { field: "name", order: "asc" as const },
    ];
    expect(mergeSorters(current, [asc("name"), desc("price")])).toEqual([
      { field: "price", order: "desc" },
      { field: "name", order: "asc" },
    ]);
  });

  it("drops a column the table no longer reports", () => {
    const current = [
      { field: "price", order: "asc" as const },
      { field: "name", order: "asc" as const },
    ];
    expect(mergeSorters(current, asc("name"))).toEqual([
      { field: "name", order: "asc" },
    ]);
    expect(mergeSorters(current, {})).toEqual([]);
  });

  it("replaces the order the page opened with when another column is clicked", () => {
    const defaults = [{ field: "name", order: "asc" as const }];
    expect(
      mergeSorters(defaults, [asc("name"), asc("price")], defaults),
    ).toEqual([{ field: "price", order: "asc" }]);
    // Clicking the default column itself is a click on it.
    expect(mergeSorters(defaults, desc("name"), defaults)).toEqual([
      { field: "name", order: "desc" },
    ]);
    // Once the user has chosen, the next column is added.
    const chosen = [{ field: "price", order: "asc" as const }];
    expect(mergeSorters(chosen, [asc("price"), asc("name")], defaults)).toEqual(
      [
        { field: "price", order: "asc" },
        { field: "name", order: "asc" },
      ],
    );
  });

  it("reads a column by its field when it has no key", () => {
    expect(mergeSorters([], { field: "sku", order: "ascend" })).toEqual([
      { field: "sku", order: "asc" },
    ]);
  });
});

describe("sortSummary", () => {
  it("names the columns in order", () => {
    expect(
      sortSummary([
        { field: "category.name", order: "asc" },
        { field: "updated_at", order: "desc" },
      ]),
    ).toBe("Sorted by Category ascending, then Updated descending");
  });
});
