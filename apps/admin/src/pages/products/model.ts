import type {
  Product,
  ProductImage,
  ProductUpdate,
  ProductVariantInput,
} from "../../api";
import { sentence } from "../../api/errors";
import type { RequestError } from "../../api/http";
import { formatAmount, formatBaht, maxSatang, toSatang } from "../../money";

// The product form as the pages handle it. What the user types is text (an
// amount is `1,290.50`, not a number); `toWire` reads it the way the API
// wants it (integer satang, trimmed, upper-cased SKUs), `validate` repeats the
// API's rules with the screen's own sentences, and `patchBody` is what an edit
// sends: only what differs from the last saved product.

export type Status = "draft" | "active" | "archived";

export const statuses: { value: Status; label: string }[] = [
  { value: "draft", label: "Draft" },
  { value: "active", label: "Active" },
  { value: "archived", label: "Archived" },
];

export const maxVariants = 50;
const maxName = 200;
const maxSku = 64;

export type VariantValues = {
  // Identifies the row on this screen; a saved variant uses its id.
  key: string;
  // The saved variant's id: absent until the API has stored the row.
  id?: string;
  sku: string;
  name: string;
  price_delta: string;
};

export type FormValues = {
  // The product's image: the upload and where to read it, absent for none.
  image: ProductImage | undefined;
  name: string;
  sku: string;
  category_id: string | undefined;
  status: Status;
  price: string;
  // `undefined` for a user without `products:view_cost`: the form has no such
  // field, the key is never sent, and it is not a change.
  cost_price: string | undefined;
  variants: VariantValues[];
};

let rowCount = 0;
export function newKey(): string {
  rowCount += 1;
  return `new-${rowCount}`;
}

export function newVariant(): VariantValues {
  return { key: newKey(), sku: "", name: "", price_delta: "0.00" };
}

export function emptyValues(canCost = true): FormValues {
  return {
    image: undefined,
    name: "",
    sku: "",
    category_id: undefined,
    status: "draft",
    price: "",
    cost_price: canCost ? "0.00" : undefined,
    variants: [newVariant()],
  };
}

export function toFormValues(product: Product): FormValues {
  return {
    image: product.image ?? undefined,
    name: product.name,
    sku: product.sku,
    category_id: product.category.id,
    status: product.status,
    price: formatAmount(product.price),
    // The API leaves the key out for a user who may not see it.
    cost_price:
      product.cost_price === undefined
        ? undefined
        : formatAmount(product.cost_price),
    variants: product.variants.map((variant) => ({
      key: variant.id,
      id: variant.id,
      sku: variant.sku,
      name: variant.name,
      price_delta: formatAmount(variant.price_delta),
    })),
  };
}

export type WireVariant = {
  key: string;
  id?: string;
  sku: string;
  name: string;
  price_delta: number;
};

// A product as the API holds it.
export type Wire = {
  // The upload, or `null` for no image (what `PATCH` takes to remove one).
  image_upload_id: string | null;
  name: string;
  sku: string;
  category_id: string;
  status: Status;
  price: number;
  // `undefined` when the form has no cost price: nothing is sent.
  cost_price: number | undefined;
  variants: WireVariant[];
};

const normalSku = (text: string) => text.trim().toUpperCase();

// The values as the API will store them, or `undefined` while the form does
// not pass `validate`.
export function toWire(values: FormValues): Wire | undefined {
  if (Object.keys(validate(values)).length > 0) {
    return undefined;
  }
  return wireOf(values);
}

// The same reading without the check, for a product the server sent: it holds
// what the API stored, which the form's rules may not agree with (a name of
// only a zero-width character is not blank to the API). Never for user input.
export function toWireUnchecked(values: FormValues): Wire {
  return wireOf(values);
}

function wireOf(values: FormValues): Wire {
  const variants: WireVariant[] = values.variants.map((row) => {
    const delta =
      row.price_delta.trim() === "" ? 0 : amountOf(row.price_delta, true);
    return {
      key: row.key,
      ...(row.id !== undefined ? { id: row.id } : {}),
      sku: normalSku(row.sku),
      name: row.name.trim(),
      price_delta: delta ?? 0,
    };
  });
  return {
    image_upload_id: values.image?.id ?? null,
    name: values.name.trim(),
    sku: normalSku(values.sku),
    category_id: values.category_id ?? "",
    status: values.status,
    price: amountOf(values.price, false) ?? 0,
    cost_price:
      values.cost_price === undefined
        ? undefined
        : (amountOf(values.cost_price, false) ?? 0),
    variants,
  };
}

function amountOf(text: string, negative: boolean): number | undefined {
  return toSatang(text, { negative });
}

export const messages = {
  nameRequired: "Name is required.",
  nameLong: "Name must be at most 200 characters.",
  skuRequired: "SKU is required.",
  skuPattern: "SKU may contain only letters, digits and hyphens.",
  skuLong: "SKU must be at most 64 characters.",
  categoryRequired: "Category is required.",
  amount: "Enter an amount like 1290.00.",
  tooLarge: "Amount is too large.",
  priceNegative: "Price cannot be negative.",
  costNegative: "Cost price cannot be negative.",
  variantNegative: "This would make the variant price negative.",
  skuTwice: "This SKU is used twice.",
  needVariant: "A product needs at least one variant.",
};

const skuShape = /^[A-Za-z0-9][A-Za-z0-9-]*$/;

function skuError(text: string): string | undefined {
  const sku = text.trim();
  if (sku === "") {
    return messages.skuRequired;
  }
  if (!skuShape.test(sku)) {
    return messages.skuPattern;
  }
  return [...sku].length > maxSku ? messages.skuLong : undefined;
}

function nameError(text: string): string | undefined {
  const name = text.trim();
  if (name === "") {
    return messages.nameRequired;
  }
  return [...name].length > maxName ? messages.nameLong : undefined;
}

export function priceError(
  text: string,
  negativeMessage: string,
): string | undefined {
  const satang = toSatang(text, { negative: true });
  if (satang === undefined) {
    return messages.amount;
  }
  if (satang < 0) {
    return negativeMessage;
  }
  return satang > maxSatang ? messages.tooLarge : undefined;
}

// What is wrong with the form, by field: `name`, `sku`, `category_id`,
// `price`, `cost_price`, and `variants.<key>.sku|name|price_delta` for a row,
// `variants` for the list. A form with no entry passes the API's rules.
export function validate(values: FormValues): Record<string, string> {
  const errors: Record<string, string> = {};
  const set = (path: string, message: string | undefined) => {
    if (message !== undefined) {
      errors[path] = message;
    }
  };
  set("name", nameError(values.name));
  set("sku", skuError(values.sku));
  if (!values.category_id) {
    set("category_id", messages.categoryRequired);
  }
  const price = priceError(values.price, messages.priceNegative);
  set("price", price);
  if (values.cost_price !== undefined) {
    set("cost_price", priceError(values.cost_price, messages.costNegative));
  }
  const priceSatang = price === undefined ? toSatang(values.price) : undefined;

  if (values.variants.length === 0) {
    set("variants", messages.needVariant);
  }
  const seen = new Set<string>();
  for (const row of values.variants) {
    const at = (field: string) => `variants.${row.key}.${field}`;
    const skuProblem = skuError(row.sku);
    set(at("sku"), skuProblem);
    if (skuProblem === undefined) {
      const sku = normalSku(row.sku);
      set(at("sku"), seen.has(sku) ? messages.skuTwice : undefined);
      seen.add(sku);
    }
    set(at("name"), nameError(row.name));
    if (row.price_delta.trim() !== "") {
      const delta = toSatang(row.price_delta, { negative: true });
      if (delta === undefined) {
        set(at("price_delta"), messages.amount);
      } else if (Math.abs(delta) > maxSatang) {
        set(at("price_delta"), messages.tooLarge);
      } else if (priceSatang !== undefined && priceSatang + delta < 0) {
        set(at("price_delta"), messages.variantNegative);
      }
    }
  }
  return errors;
}

// What a variant sells for: the product's price plus its difference, in
// satang; `undefined` while either does not read as an amount.
export function sellsFor(price: string, delta: string): number | undefined {
  const base = toSatang(price);
  const difference =
    delta.trim() === "" ? 0 : toSatang(delta, { negative: true });
  if (base === undefined || difference === undefined) {
    return undefined;
  }
  return base + difference;
}

export function sellsForText(price: string, delta: string): string {
  const satang = sellsFor(price, delta);
  return satang === undefined ? "–" : formatBaht(satang);
}

function sameVariants(a: WireVariant[], b: WireVariant[]): boolean {
  if (a.length !== b.length) {
    return false;
  }
  const saved = new Map(b.map((variant) => [variant.id, variant]));
  return a.every((variant) => {
    const was = variant.id === undefined ? undefined : saved.get(variant.id);
    return (
      was !== undefined &&
      was.sku === variant.sku &&
      was.name === variant.name &&
      was.price_delta === variant.price_delta
    );
  });
}

export function variantInputs(variants: WireVariant[]): ProductVariantInput[] {
  return variants.map((variant) => ({
    ...(variant.id !== undefined ? { id: variant.id } : {}),
    sku: variant.sku,
    name: variant.name,
    price_delta: variant.price_delta,
  }));
}

// What an edit sends besides `version`: only the fields that differ from the
// saved product, and the whole `variants` array when any variant differs (the
// API takes the complete set). `undefined` when nothing differs.
export function patchBody(
  now: Wire,
  saved: Wire,
): Omit<ProductUpdate, "version"> | undefined {
  const body: Omit<ProductUpdate, "version"> = {};
  if (now.image_upload_id !== saved.image_upload_id) {
    body.image_upload_id = now.image_upload_id;
  }
  if (now.name !== saved.name) {
    body.name = now.name;
  }
  if (now.sku !== saved.sku) {
    body.sku = now.sku;
  }
  if (now.category_id !== saved.category_id) {
    body.category_id = now.category_id;
  }
  if (now.status !== saved.status) {
    body.status = now.status;
  }
  if (now.price !== saved.price) {
    body.price = now.price;
  }
  if (now.cost_price !== undefined && now.cost_price !== saved.cost_price) {
    body.cost_price = now.cost_price;
  }
  if (!sameVariants(now.variants, saved.variants)) {
    body.variants = variantInputs(now.variants);
  }
  return Object.keys(body).length > 0 ? body : undefined;
}

// The text of one field, or of one variant's field, for the error paths above.
export function valueAt(values: FormValues, path: string): string | undefined {
  const row = /^variants\.([^.]+)\.(sku|name|price_delta)$/.exec(path);
  if (row) {
    const variant = values.variants.find((item) => item.key === row[1]);
    return variant?.[row[2] as "sku" | "name" | "price_delta"];
  }
  if (path === "image") {
    return values.image?.id ?? "";
  }
  const field = path as keyof Omit<FormValues, "variants" | "image">;
  return path in values ? (values[field] ?? "") : undefined;
}

const shownFields = new Set([
  "sku",
  "name",
  "category_id",
  "status",
  "price",
  "cost_price",
]);

// A 422 sorted by where it can be shown. `keys[n]` is the key of the row that
// was sent as `variants[n]`; an error for a row that is gone, or for something
// the form has no field for, is `rest` (shown in an alert at the top).
export function sortServerErrors(
  error: RequestError,
  keys: string[],
): { fields: Record<string, string>; rest: string[] } {
  const fields: Record<string, string> = {};
  const rest: string[] = [];
  for (const [path, list] of Object.entries(error.errors ?? {})) {
    const first = Array.isArray(list) ? list[0] : undefined;
    if (typeof first !== "string") {
      continue;
    }
    const text = sentence(first);
    if (path === "image_upload_id") {
      // The form's field is `image`; its message is a sentence of its own.
      fields["image"] = `The image ${first}.`;
      continue;
    }
    const row = /^variants\.(\d+)\.(sku|name|price_delta)$/.exec(path);
    const key = row ? keys[Number(row[1])] : undefined;
    if (row && key !== undefined) {
      fields[`variants.${key}.${row[2]}`] = text;
    } else if (shownFields.has(path)) {
      fields[path] = text;
    } else {
      const variant = /^variants\.(\d+)\./.exec(path);
      rest.push(variant ? `Variant ${Number(variant[1]) + 1}: ${text}` : text);
    }
  }
  return { fields, rest };
}

// The paths whose text differs between two states of the form.
export function changedPaths(before: FormValues, after: FormValues): string[] {
  const paths: string[] = [];
  if (before.image?.id !== after.image?.id) {
    paths.push("image");
  }
  for (const field of [
    "name",
    "sku",
    "category_id",
    "status",
    "price",
    "cost_price",
  ] as const) {
    if (before[field] !== after[field]) {
      paths.push(field);
    }
  }
  const was = new Map(before.variants.map((row) => [row.key, row]));
  for (const row of after.variants) {
    const old = was.get(row.key);
    for (const field of ["sku", "name", "price_delta"] as const) {
      if (old?.[field] !== row[field]) {
        paths.push(`variants.${row.key}.${field}`);
      }
    }
  }
  return paths;
}
