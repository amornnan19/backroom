import type { CategoryNode } from "../../api";

// The category tree as the page handles it. The API owns the rules (a tree at
// most 4 levels deep, no category under itself or one of its descendants,
// positions numbered from 0 among siblings); the page repeats them so that a
// move the API would refuse is refused without a request, and so that a move
// that will be accepted can be shown before the answer arrives.

export const maxDepth = 4;

export const depthMessage = "Categories can be nested 4 levels deep at most.";

// The node of every id, and the parent of every id (null for a root).
export type Index = {
  nodes: Map<string, CategoryNode>;
  parents: Map<string, string | null>;
};

export function indexTree(roots: CategoryNode[]): Index {
  const nodes = new Map<string, CategoryNode>();
  const parents = new Map<string, string | null>();
  const visit = (list: CategoryNode[], parent: string | null) => {
    for (const node of list) {
      nodes.set(node.id, node);
      parents.set(node.id, parent);
      visit(node.children, node.id);
    }
  };
  visit(roots, null);
  return { nodes, parents };
}

// The siblings of a parent, in order (the roots for null).
export function childrenOf(
  roots: CategoryNode[],
  index: Index,
  parent: string | null,
): CategoryNode[] {
  return parent === null ? roots : (index.nodes.get(parent)?.children ?? []);
}

// A root is depth 1.
export function depthOf(index: Index, id: string): number {
  let depth = 0;
  for (
    let current: string | null | undefined = id;
    current != null;
    current = index.parents.get(current)
  ) {
    depth += 1;
  }
  return depth;
}

// The levels of the subtree under a node, the node included: 1 for a leaf.
export function heightOf(node: CategoryNode): number {
  return 1 + Math.max(0, ...node.children.map(heightOf));
}

// True for the node itself and for everything under it.
export function isInside(index: Index, id: string, ancestor: string): boolean {
  for (
    let current: string | null | undefined = id;
    current != null;
    current = index.parents.get(current)
  ) {
    if (current === ancestor) {
      return true;
    }
  }
  return false;
}

// Why a node cannot go under `parent` (null: the top level), or undefined:
// "inside" for the node itself and what is under it, "depth" when the node
// and everything under it would end below the fourth level.
export type Refusal = "inside" | "depth";

export function refusal(
  index: Index,
  id: string,
  parent: string | null,
): Refusal | undefined {
  const node = index.nodes.get(id);
  if (!node || parent === null) {
    return undefined;
  }
  if (isInside(index, parent, id)) {
    return "inside";
  }
  if (depthOf(index, parent) + heightOf(node) > maxDepth) {
    return "depth";
  }
  return undefined;
}

// The number of products in a category and in everything under it. The API
// counts the direct ones only (`product_count`); a parent shows this total.
export function branchProducts(node: CategoryNode): number {
  return node.children.reduce(
    (sum, child) => sum + branchProducts(child),
    node.product_count,
  );
}

// The tree after a rename, as the API will have it.
export function renamed(
  roots: CategoryNode[],
  id: string,
  name: string,
): CategoryNode[] {
  const walk = (list: CategoryNode[]): CategoryNode[] =>
    list.map((node) =>
      node.id === id
        ? { ...node, name, version: node.version + 1 }
        : { ...node, children: walk(node.children) },
    );
  return walk(roots);
}

// The tree after a move, as the API will have it: the node leaves its list and
// takes `position` (clamped to the end) among the new siblings, both lists are
// numbered from 0 again, and only the moved node gets a new version.
export function moved(
  roots: CategoryNode[],
  id: string,
  parent: string | null,
  position: number,
): CategoryNode[] {
  const index = indexTree(roots);
  const node = index.nodes.get(id);
  if (!node) {
    return roots;
  }
  const renumber = (list: CategoryNode[]) =>
    list.map((item, i) =>
      item.position === i ? item : { ...item, position: i },
    );
  const without = (list: CategoryNode[]) =>
    list.filter((item) => item.id !== id);
  const place = (list: CategoryNode[]) => {
    const rest = without(list);
    const at = Math.min(Math.max(0, position), rest.length);
    const next = [...rest];
    next.splice(at, 0, {
      ...node,
      parent_id: parent,
      version: node.version + 1,
    });
    return renumber(next);
  };
  const oldParent = index.parents.get(id) ?? null;
  const walk = (list: CategoryNode[], owner: string | null): CategoryNode[] => {
    let out = list.map((item) => ({
      ...item,
      children: walk(item.children, item.id),
    }));
    if (owner === parent) {
      out = place(out);
    } else if (owner === oldParent) {
      out = renumber(without(out));
    }
    return out;
  };
  return walk(roots, null);
}

// What a drop on the tree means, from the `onDrop` information rc-tree gives
// Ant Design's Tree (the shapes it emits are written down in the drop helper
// of categories.test.tsx). `target` is the node rc-tree reports, `onto` is
// `!dropToGap`, `open` is whether that node is shown expanded.
//   - onto an expanded node that has children: the line is drawn at its
//     first-child slot, so the dragged node becomes its first child;
//   - onto any other node (a leaf, or one that is collapsed): its last child;
//   - otherwise it was dropped above (`after` false: only above the first
//     root) or below (`after` true) `target`, among its siblings.
export type Drop = {
  dragged: string;
  target: string;
  onto: boolean;
  after: boolean;
  open: boolean;
};

// The parent and the position (among the siblings that stay, which is how the
// API counts) a drop asks for.
export function dropTarget(
  roots: CategoryNode[],
  index: Index,
  drop: Drop,
): { parent: string | null; position: number } | undefined {
  if (!index.nodes.has(drop.dragged) || !index.nodes.has(drop.target)) {
    return undefined;
  }
  if (drop.onto) {
    const all = childrenOf(roots, index, drop.target);
    if (drop.open && all.length > 0) {
      return { parent: drop.target, position: 0 };
    }
    const kids = all.filter((node) => node.id !== drop.dragged);
    return { parent: drop.target, position: kids.length };
  }
  const parent = index.parents.get(drop.target) ?? null;
  const siblings = childrenOf(roots, index, parent).filter(
    (node) => node.id !== drop.dragged,
  );
  const at = siblings.findIndex((node) => node.id === drop.target);
  if (at < 0) {
    // The target is the dragged node itself: dropped on its own place.
    return undefined;
  }
  return { parent, position: at + (drop.after ? 1 : 0) };
}

// Where a node is now: its parent and position, so a move to the same place
// can be left out.
export function placeOf(index: Index, id: string) {
  return {
    parent: index.parents.get(id) ?? null,
    position: index.nodes.get(id)?.position ?? 0,
  };
}

export function productsText(count: number): string {
  return count === 0 ? "" : count === 1 ? "1 product" : `${count} products`;
}
