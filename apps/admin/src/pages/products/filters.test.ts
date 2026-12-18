import { describe, expect, it } from "vitest";
import {
  activeCount,
  noFilters,
  priceText,
  readFilters,
  statusText,
  writeFilters,
} from "./filters";

describe("writeFilters and readFilters", () => {
  it("write nothing for no filters", () => {
    expect(writeFilters(noFilters)).toEqual([]);
    expect(readFilters([])).toEqual(noFilters);
  });

  it("round-trip every filter", () => {
    const filters = {
      search: "tee",
      status: ["draft", "active"] as ("draft" | "active")[],
      category: "c1",
      priceFrom: 10000,
      priceTo: 50000,
    };
    const written = writeFilters(filters);
    expect(written).toEqual([
      {
        operator: "or",
        value: [
          { field: "name", operator: "contains", value: "tee" },
          { field: "sku", operator: "contains", value: "tee" },
        ],
      },
      { field: "status", operator: "in", value: ["draft", "active"] },
      { field: "category.id", operator: "eq", value: "c1" },
      { field: "price", operator: "between", value: [10000, 50000] },
    ]);
    expect(readFilters(written)).toEqual(filters);
  });

  it("write gte and lte for one end of the price", () => {
    expect(writeFilters({ ...noFilters, priceFrom: 100 })).toEqual([
      { field: "price", operator: "gte", value: 100 },
    ]);
    expect(writeFilters({ ...noFilters, priceTo: 100 })).toEqual([
      { field: "price", operator: "lte", value: 100 },
    ]);
    // A price of 0 is a price.
    expect(writeFilters({ ...noFilters, priceFrom: 0 })).toEqual([
      { field: "price", operator: "gte", value: 0 },
    ]);
  });

  it("trim the search, and drop a blank one", () => {
    expect(writeFilters({ ...noFilters, search: "  " })).toEqual([]);
    expect(
      readFilters(writeFilters({ ...noFilters, search: " a " })).search,
    ).toBe("a");
  });

  it("read the text a URL gives back", () => {
    expect(
      readFilters([
        { field: "price", operator: "between", value: ["29000", "120000"] },
        { field: "status", operator: "in", value: ["active", "sold"] },
      ]),
    ).toEqual({
      ...noFilters,
      status: ["active"],
      priceFrom: 29000,
      priceTo: 120000,
    });
    // A list with one item can come back as an object, or as one value.
    expect(
      readFilters([{ field: "status", operator: "in", value: { 0: "draft" } }])
        .status,
    ).toEqual(["draft"]);
    expect(
      readFilters([{ field: "status", operator: "eq", value: "draft" }]).status,
    ).toEqual(["draft"]);
  });

  it("ignore what is not a price", () => {
    expect(
      readFilters([{ field: "price", operator: "gte", value: "abc" }])
        .priceFrom,
    ).toBeUndefined();
    expect(
      readFilters([{ field: "price", operator: "gte", value: "-5" }]).priceFrom,
    ).toBeUndefined();
  });
});

describe("activeCount", () => {
  it("counts status, category and price once each, and not the search", () => {
    expect(activeCount(noFilters)).toBe(0);
    expect(activeCount({ ...noFilters, search: "x" })).toBe(0);
    expect(
      activeCount({
        search: "x",
        status: ["draft", "active"],
        category: "c",
        priceFrom: 1,
        priceTo: 2,
      }),
    ).toBe(3);
    expect(activeCount({ ...noFilters, priceTo: 0 })).toBe(1);
  });
});

describe("tag text", () => {
  it("says the statuses and the price", () => {
    expect(statusText({ ...noFilters, status: ["draft", "active"] })).toBe(
      "Draft, Active",
    );
    expect(priceText({ ...noFilters, priceFrom: 10000, priceTo: 50000 })).toBe(
      "฿100.00 – ฿500.00",
    );
    expect(priceText({ ...noFilters, priceFrom: 10000 })).toBe("from ฿100.00");
    expect(priceText({ ...noFilters, priceTo: 50000 })).toBe("up to ฿500.00");
  });
});
