import { describe, expect, it } from "vitest";
import type { CategoryNode } from "../../api";
import {
  branchProducts,
  dropTarget,
  heightOf,
  indexTree,
  moved,
  productsText,
  refusal,
  renamed,
} from "./tree";

function node(
  id: string,
  position: number,
  children: CategoryNode[] = [],
  parent: string | null = null,
): CategoryNode {
  return {
    id,
    name: id.toUpperCase(),
    parent_id: parent,
    position,
    version: 1,
    product_count: 0,
    children: children.map((child) => ({ ...child, parent_id: id })),
  };
}

// a [0] > b [0] > c [0]; a > d [1]; e [1] > f [0], g [1]
const roots = [
  node("a", 0, [node("b", 0, [node("c", 0)]), node("d", 1)]),
  node("e", 1, [node("f", 0), node("g", 1)]),
];

const ids = (list: CategoryNode[]) => list.map((entry) => entry.id).join("");

describe("category tree helpers", () => {
  const index = indexTree(roots);

  it("knows depth and height", () => {
    expect(heightOf(index.nodes.get("a")!)).toBe(3);
    expect(heightOf(index.nodes.get("c")!)).toBe(1);
  });

  it("refuses a cycle and a fifth level, and allows the rest", () => {
    expect(refusal(index, "a", "a")).toBe("inside");
    expect(refusal(index, "a", "c")).toBe("inside");
    expect(refusal(index, "a", "f")).toBe("depth"); // 2 + 3 = 5
    expect(refusal(index, "a", "e")).toBeUndefined(); // 1 + 3 = 4
    expect(refusal(index, "a", null)).toBeUndefined();
    expect(refusal(index, "b", "f")).toBeUndefined(); // 2 + 2 = 4
  });

  it("moves within a parent and between parents, numbering both lists from 0", () => {
    const within = moved(roots, "d", "a", 0);
    expect(ids(within[0]!.children)).toBe("db");
    expect(within[0]!.children.map((c) => c.position)).toEqual([0, 1]);
    expect(within[0]!.children[0]!.version).toBe(2);
    expect(within[0]!.children[1]!.version).toBe(1);

    const across = moved(roots, "b", "e", 1);
    expect(ids(across[0]!.children)).toBe("d");
    expect(across[0]!.children[0]!.position).toBe(0);
    expect(ids(across[1]!.children)).toBe("fbg");
    expect(across[1]!.children.map((c) => c.position)).toEqual([0, 1, 2]);
    expect(across[1]!.children[1]!.children.map((c) => c.id)).toEqual(["c"]);

    const top = moved(roots, "f", null, 99);
    expect(ids(top)).toBe("aef");
    expect(ids(top[1]!.children)).toBe("g");
    expect(top[1]!.children[0]!.position).toBe(0);
  });

  it("changes a name and the version of that node only", () => {
    const next = renamed(roots, "c", "Cee");
    expect(next[0]!.children[0]!.children[0]).toMatchObject({
      name: "Cee",
      version: 2,
    });
    expect(next[0]!.children[0]!.version).toBe(1);
  });

  it("reads a drop onto a leaf or a collapsed node as its last child, and onto an expanded one that has children as its first", () => {
    const onto = (target: string, open: boolean, dragged = "d") =>
      dropTarget(roots, index, {
        dragged,
        target,
        onto: true,
        after: false,
        open,
      });
    // A leaf (rc-tree reports it as expanded all the same, when it is in the
    // expanded keys): nothing to be first of.
    expect(onto("g", true)).toEqual({ parent: "g", position: 0 });
    // A collapsed parent: last, among the children that stay.
    expect(onto("e", false)).toEqual({ parent: "e", position: 2 });
    expect(onto("a", false, "f")).toEqual({ parent: "a", position: 2 });
    expect(onto("a", false, "d")).toEqual({ parent: "a", position: 1 });
    // An expanded parent with children: the line is at its first-child slot.
    expect(onto("e", true)).toEqual({ parent: "e", position: 0 });
    expect(onto("a", true, "f")).toEqual({ parent: "a", position: 0 });
  });

  it("reads a drop between nodes as a position among the siblings that stay", () => {
    const beside = (
      dragged: string,
      target: string,
      after: boolean,
    ): ReturnType<typeof dropTarget> =>
      dropTarget(roots, index, {
        dragged,
        target,
        onto: false,
        after,
        open: false,
      });
    expect(beside("d", "g", false)).toEqual({ parent: "e", position: 1 });
    expect(beside("d", "g", true)).toEqual({ parent: "e", position: 2 });
    // Dragged from the same list: it does not count.
    expect(beside("b", "d", true)).toEqual({ parent: "a", position: 1 });
    expect(beside("f", "a", false)).toEqual({ parent: null, position: 0 });
    expect(beside("b", "b", true)).toBeUndefined();
  });

  it("totals the products of a branch", () => {
    const withCounts = node("a", 0, [
      {
        ...node("b", 0, [{ ...node("c", 0), product_count: 3 }]),
        product_count: 1,
      },
      node("d", 1),
    ]);
    expect(branchProducts(withCounts)).toBe(4);
    expect(branchProducts(node("d", 1))).toBe(0);
  });

  it("words the count of products", () => {
    expect(productsText(0)).toBe("");
    expect(productsText(1)).toBe("1 product");
    expect(productsText(2)).toBe("2 products");
  });
});
