import type { CrudFilter } from "@refinedev/core";
import { formatBaht } from "../../money";
import { statuses, type Status } from "./model";

// The filters of the products list as the screen shows them, and the
// `CrudFilter`s they are kept as (in the URL, and sent to the API). The search
// box is an `or` group of `name contains` and `sku contains`; the panel's
// fields are `status in`, `category.id eq` and `price gte` / `lte` /
// `between`. A value that came back from the URL is text, so every value is
// read as either.

export type ListFilters = {
  search: string;
  status: Status[];
  category: string | undefined;
  // Satang.
  priceFrom: number | undefined;
  priceTo: number | undefined;
};

export const noFilters: ListFilters = {
  search: "",
  status: [],
  category: undefined,
  priceFrom: undefined,
  priceTo: undefined,
};

const isStatus = (value: unknown): value is Status =>
  statuses.some((status) => status.value === value);

function satang(value: unknown): number | undefined {
  if (value === null || value === undefined || value === "") {
    return undefined;
  }
  const n = Number(value);
  return Number.isSafeInteger(n) && n >= 0 ? n : undefined;
}

function list(value: unknown): unknown[] {
  if (Array.isArray(value)) {
    return value;
  }
  // qs reads a list with one item written as an object in some shapes.
  return value !== null && typeof value === "object"
    ? Object.values(value)
    : [value];
}

export function readFilters(filters: CrudFilter[]): ListFilters {
  const read: ListFilters = { ...noFilters };
  for (const filter of filters) {
    if (filter.operator === "or" || filter.operator === "and") {
      for (const part of list(filter.value) as CrudFilter[]) {
        if (
          "field" in part &&
          part.operator === "contains" &&
          (part.field === "name" || part.field === "sku") &&
          typeof part.value === "string"
        ) {
          read.search = part.value;
        }
      }
      continue;
    }
    if (!("field" in filter)) {
      continue;
    }
    if (filter.field === "status") {
      read.status = list(filter.value).filter(isStatus);
    } else if (filter.field === "category.id" && filter.operator === "eq") {
      read.category = String(filter.value);
    } else if (filter.field === "price") {
      if (filter.operator === "gte") {
        read.priceFrom = satang(filter.value);
      } else if (filter.operator === "lte") {
        read.priceTo = satang(filter.value);
      } else if (filter.operator === "between") {
        const [from, to] = list(filter.value);
        read.priceFrom = satang(from);
        read.priceTo = satang(to);
      }
    }
  }
  return read;
}

export function writeFilters(read: ListFilters): CrudFilter[] {
  const filters: CrudFilter[] = [];
  const search = read.search.trim();
  if (search !== "") {
    filters.push({
      operator: "or",
      value: [
        { field: "name", operator: "contains", value: search },
        { field: "sku", operator: "contains", value: search },
      ],
    });
  }
  if (read.status.length > 0) {
    filters.push({ field: "status", operator: "in", value: read.status });
  }
  if (read.category !== undefined) {
    filters.push({
      field: "category.id",
      operator: "eq",
      value: read.category,
    });
  }
  if (read.priceFrom !== undefined && read.priceTo !== undefined) {
    filters.push({
      field: "price",
      operator: "between",
      value: [read.priceFrom, read.priceTo],
    });
  } else if (read.priceFrom !== undefined) {
    filters.push({ field: "price", operator: "gte", value: read.priceFrom });
  } else if (read.priceTo !== undefined) {
    filters.push({ field: "price", operator: "lte", value: read.priceTo });
  }
  return filters;
}

// The panel's filters that are on: status, category and price count one each.
export function activeCount(read: ListFilters): number {
  return (
    (read.status.length > 0 ? 1 : 0) +
    (read.category !== undefined ? 1 : 0) +
    (read.priceFrom !== undefined || read.priceTo !== undefined ? 1 : 0)
  );
}

export function statusText(read: ListFilters): string {
  return read.status
    .map((value) => statuses.find((status) => status.value === value)?.label)
    .join(", ");
}

export function priceText(read: ListFilters): string {
  if (read.priceFrom !== undefined && read.priceTo !== undefined) {
    return `${formatBaht(read.priceFrom)} – ${formatBaht(read.priceTo)}`;
  }
  return read.priceFrom !== undefined
    ? `from ${formatBaht(read.priceFrom)}`
    : `up to ${formatBaht(read.priceTo ?? 0)}`;
}
