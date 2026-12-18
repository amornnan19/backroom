import { describe, expect, it } from "vitest";
import type { Product } from "../../api";
import { prod, seedProducts } from "../../test/fake-api";
import {
  changedPaths,
  emptyValues,
  patchBody,
  sortServerErrors,
  sellsForText,
  toFormValues,
  toWire,
  validate,
  type FormValues,
} from "./model";

function oxford(): Product {
  const row = seedProducts().find((item) => item.id === prod.oxford)!;
  return { ...row, category: { id: row.category.id, name: "Tops" } };
}

function valid(): FormValues {
  return toFormValues(oxford());
}

describe("validate", () => {
  it("passes a product the API sent", () => {
    expect(validate(valid())).toEqual({});
  });

  it("repeats the API's messages", () => {
    const values: FormValues = {
      ...emptyValues(),
      variants: [
        { key: "a", sku: "x y", name: "", price_delta: "1.234" },
        { key: "b", sku: "", name: "n", price_delta: "" },
        { key: "c", sku: "dup", name: "n", price_delta: "0" },
        { key: "d", sku: "DUP", name: "n", price_delta: "0" },
      ],
    };
    expect(validate(values)).toEqual({
      name: "Name is required.",
      sku: "SKU is required.",
      category_id: "Category is required.",
      price: "Enter an amount like 1290.00.",
      "variants.a.sku": "SKU may contain only letters, digits and hyphens.",
      "variants.a.name": "Name is required.",
      "variants.a.price_delta": "Enter an amount like 1290.00.",
      "variants.b.sku": "SKU is required.",
      "variants.d.sku": "This SKU is used twice.",
    });
  });

  it("checks lengths and the shape of a SKU", () => {
    const values = { ...valid(), name: "x".repeat(201), sku: "a".repeat(65) };
    expect(validate(values)).toEqual({
      name: "Name must be at most 200 characters.",
      sku: "SKU must be at most 64 characters.",
    });
    expect(validate({ ...valid(), sku: "-A" }).sku).toBe(
      "SKU may contain only letters, digits and hyphens.",
    );
    expect(validate({ ...valid(), sku: "ſku" }).sku).toBe(
      "SKU may contain only letters, digits and hyphens.",
    );
    expect(validate({ ...valid(), sku: "a".repeat(64) })).toEqual({});
  });

  it("refuses a negative or an oversize amount", () => {
    expect(validate({ ...valid(), price: "-1" }).price).toBe(
      "Price cannot be negative.",
    );
    expect(validate({ ...valid(), cost_price: "-1" }).cost_price).toBe(
      "Cost price cannot be negative.",
    );
    expect(validate({ ...valid(), price: "1000000000" }).price).toBe(
      "Amount is too large.",
    );
    expect(validate({ ...valid(), price: "999999999.99" })).toEqual({});
  });

  it("refuses a variant that would sell below zero, against the price in effect", () => {
    const values = valid();
    values.variants[0]!.price_delta = "-790.01";
    expect(validate(values)).toEqual({
      [`variants.${values.variants[0]!.key}.price_delta`]:
        "This would make the variant price negative.",
    });
    values.variants[0]!.price_delta = "-790";
    expect(validate(values)).toEqual({});
    // A price that is not an amount says so on the price only.
    expect(validate({ ...values, price: "abc" })).toEqual({
      price: "Enter an amount like 1290.00.",
    });
  });
});

describe("toWire", () => {
  it("reads the form as the API holds it", () => {
    const values = valid();
    values.name = "  Oxford  ";
    values.sku = " shirt-1 ";
    values.price = "1,290.5";
    values.variants[1]!.price_delta = "";
    expect(toWire(values)).toEqual({
      image_upload_id: null,
      name: "Oxford",
      sku: "SHIRT-1",
      category_id: values.category_id,
      status: "active",
      price: 129050,
      cost_price: 35000,
      variants: [
        {
          key: values.variants[0]!.key,
          id: values.variants[0]!.id,
          sku: "SHIRT-OXFORD-L",
          name: "Oxford Shirt L",
          price_delta: 2000,
        },
        {
          key: values.variants[1]!.key,
          id: values.variants[1]!.id,
          sku: "SHIRT-OXFORD-M",
          name: "Oxford Shirt M",
          price_delta: 0,
        },
      ],
    });
  });

  it("is undefined while the form is not valid", () => {
    expect(toWire({ ...valid(), name: "" })).toBeUndefined();
  });
});

describe("patchBody", () => {
  const saved = toWire(valid())!;

  it("is undefined when nothing differs, whatever the spelling of the text", () => {
    const values = valid();
    values.name = " Oxford Shirt ";
    values.sku = "shirt-oxford";
    values.price = "790";
    values.cost_price = "350.0";
    expect(patchBody(toWire(values)!, saved)).toBeUndefined();
  });

  it("holds only the fields that differ", () => {
    const values = valid();
    values.name = "New";
    values.cost_price = "1";
    expect(patchBody(toWire(values)!, saved)).toEqual({
      name: "New",
      cost_price: 100,
    });
  });

  it("sends the image only when it changed, and null when it was removed", () => {
    const image = { id: "0194a8f0-0000-7000-8000-000000000401", url: "/u" };
    const withImage = valid();
    withImage.image = image;
    expect(patchBody(toWire(withImage)!, saved)).toEqual({
      image_upload_id: image.id,
    });
    const savedWithImage = toWire(withImage)!;
    expect(patchBody(savedWithImage, savedWithImage)).toBeUndefined();
    expect(patchBody(toWire(valid())!, savedWithImage)).toEqual({
      image_upload_id: null,
    });
    // The same upload with another url is not a change.
    const sameUpload = valid();
    sameUpload.image = { ...image, url: "/other" };
    expect(patchBody(toWire(sameUpload)!, savedWithImage)).toBeUndefined();
  });

  it("holds the whole variants array, ids first, when any variant differs", () => {
    const values = valid();
    values.variants[1]!.name = "Medium";
    expect(patchBody(toWire(values)!, saved)).toEqual({
      variants: [
        {
          id: values.variants[0]!.id,
          sku: "SHIRT-OXFORD-L",
          name: "Oxford Shirt L",
          price_delta: 2000,
        },
        {
          id: values.variants[1]!.id,
          sku: "SHIRT-OXFORD-M",
          name: "Medium",
          price_delta: 0,
        },
      ],
    });
  });

  it("sees a variant added, one removed, and the rows in another order as they are", () => {
    const added = valid();
    added.variants.push({ key: "n", sku: "x", name: "x", price_delta: "0" });
    expect(patchBody(toWire(added)!, saved)?.variants).toHaveLength(3);
    expect(patchBody(toWire(added)!, saved)?.variants?.[2]).toEqual({
      sku: "X",
      name: "x",
      price_delta: 0,
    });

    const removed = valid();
    removed.variants.pop();
    expect(patchBody(toWire(removed)!, saved)?.variants).toHaveLength(1);

    // The order of the rows is the user's; the API sorts by SKU.
    const swapped = valid();
    swapped.variants.reverse();
    expect(patchBody(toWire(swapped)!, saved)).toBeUndefined();
  });
});

describe("sortServerErrors", () => {
  it("puts an error on its field, and a row's error on the row that was sent", () => {
    const { fields, rest } = sortServerErrors(
      {
        statusCode: 422,
        message: "Validation failed",
        errors: {
          sku: ["already exists"],
          "variants.1.sku": ["already exists"],
          "variants.0.price_delta": ["would make the variant price negative"],
        },
      },
      ["row-a", "row-b"],
    );
    expect(fields).toEqual({
      sku: "Already exists.",
      "variants.row-b.sku": "Already exists.",
      "variants.row-a.price_delta": "Would make the variant price negative.",
    });
    expect(rest).toEqual([]);
  });

  it("puts the image's error on the image, in a sentence of its own", () => {
    const { fields, rest } = sortServerErrors(
      {
        statusCode: 422,
        message: "Validation failed",
        errors: { image_upload_id: ["does not exist"] },
      },
      [],
    );
    expect(fields).toEqual({ image: "The image does not exist." });
    expect(rest).toEqual([]);
  });

  it("leaves what has no field to the alert", () => {
    const { fields, rest } = sortServerErrors(
      {
        statusCode: 422,
        message: "Validation failed",
        errors: {
          variants: ["must have at most 50 variants"],
          "variants.1.id": ["does not belong to this product"],
          "variants.9.sku": ["already exists"],
          version: ["is required"],
        },
      },
      ["row-a", "row-b"],
    );
    expect(fields).toEqual({});
    expect(rest).toEqual([
      "Must have at most 50 variants.",
      "Variant 2: Does not belong to this product.",
      "Variant 10: Already exists.",
      "Is required.",
    ]);
  });
});

describe("changedPaths", () => {
  it("names what differs, rows by key", () => {
    const before = valid();
    const after = valid();
    after.name = "x";
    after.variants[1]!.sku = "y";
    expect(changedPaths(before, after)).toEqual([
      "name",
      `variants.${after.variants[1]!.key}.sku`,
    ]);
  });

  it("names the image when the upload differs", () => {
    const before = valid();
    const after = valid();
    after.image = { id: "0194a8f0-0000-7000-8000-000000000401", url: "/u" };
    expect(changedPaths(before, after)).toEqual(["image"]);
    expect(changedPaths(after, { ...after })).toEqual([]);
  });
});

describe("sellsForText", () => {
  it("is the price plus the difference, or a dash", () => {
    expect(sellsForText("1,290", "-100.50")).toBe("฿1,189.50");
    expect(sellsForText("1290", "")).toBe("฿1,290.00");
    expect(sellsForText("", "5")).toBe("–");
    expect(sellsForText("5", "x")).toBe("–");
  });
});
