import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import type { TreeProps } from "antd";
import { createElement, StrictMode, type ComponentType } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import App from "../../App";
import { resetSession } from "../../providers/auth-provider";
import {
  apiError,
  cat,
  installFakeApi,
  password,
  user,
} from "../../test/fake-api";

// The tree's `onDrop` is Ant Design's, and a real drag needs layout that jsdom
// does not have. The page's Tree is wrapped so a test can hand `onDrop` the
// information Ant Design gives it for "onto a node" and "between nodes".
const tree = vi.hoisted(() => ({ props: undefined as unknown }));
vi.mock("antd", async (importOriginal) => {
  const actual = await importOriginal<typeof import("antd")>();
  const Tree = (props: TreeProps) => {
    tree.props = props;
    return createElement(actual.Tree as ComponentType<TreeProps>, props);
  };
  return { ...actual, Tree };
});

const treeProps = () => tree.props as TreeProps;

const base = "/api/v1/categories";
const treeKey = `GET ${base}/tree`;
const moveKey = (id: string) => `POST ${base}/${id}/move`;
const renameKey = (id: string) => `PATCH ${base}/${id}`;
const deleteKey = (id: string) => `DELETE ${base}/${id}`;

type Api = ReturnType<typeof installFakeApi>;

function renderAt(path: string, strict = false) {
  window.history.pushState({}, "", path);
  return render(
    strict ? (
      <StrictMode>
        <App />
      </StrictMode>
    ) : (
      <App />
    ),
  );
}

async function openPage() {
  renderAt("/categories");
  await screen.findByRole("heading", { name: "Categories" });
  await screen.findByText("T-Shirts");
}

// The names of the tree, top to bottom as they are on screen.
function order() {
  return [...document.querySelectorAll(".backroom-category-name")].map(
    (el) => el.textContent,
  );
}

const original = [
  "Clothing",
  "Tops",
  "T-Shirts",
  "Bottoms",
  "Accessories",
  "Bags",
  "Hats",
];

// jsdom never finishes a CSS animation, and Ant Design waits for the end of
// one before it hides a dialog or a menu and before it says a dialog has
// opened. This ends every one that is running.
function endMotion() {
  for (const el of document.querySelectorAll(
    '[class*="-leave-active"], [class*="-enter-active"], [class*="-appear-active"]',
  )) {
    fireEvent.animationEnd(el);
    fireEvent.transitionEnd(el);
  }
}

// `waitFor`, with the animations ended each time it looks.
function until(check: () => void) {
  return waitFor(() => {
    endMotion();
    check();
  });
}

const more = (name: string) =>
  screen.getByRole("button", { name: `Actions for ${name}` });

// The row menu on screen (the sider has a menu too, and a closed one stays in
// the page, hidden).
function menuElement() {
  return [...document.querySelectorAll<HTMLElement>(".ant-dropdown-menu")].find(
    (el) => !el.closest(".ant-dropdown-hidden"),
  );
}

async function openMenu(name: string) {
  // A menu that was just used may still be closing.
  await until(() => expect(menuElement()).toBeUndefined());
  fireEvent.click(more(name));
  await until(() => expect(menuElement()).toBeDefined());
  // An opened menu takes focus three animation frames later (rc-dropdown's
  // `raf(focusMenu, 3)`; not at all when its first item is disabled). A test
  // that picks an item before that sees the menu take focus back after the
  // screen has already moved it: the fake API answers within those frames,
  // which no person can. So the menu is handed over only after the frames it
  // asked for when it opened have run, and one more.
  for (let frame = 0; frame < 4; frame += 1) {
    await act(
      () => new Promise<void>((done) => requestAnimationFrame(() => done())),
    );
  }
}

// A disabled item carries its reason as a second line, which is part of its
// name ("Move up Already first."), so the item is found by its first words.
const menuItem = (name: string) =>
  within(menuElement()!).getByRole("menuitem", {
    name: new RegExp(`^${name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}(\\s|$)`),
  });

async function closeMenu() {
  fireEvent.mouseDown(document.body);
  await until(() => expect(menuElement()).toBeUndefined());
}

async function choose(name: string, item: string) {
  await openMenu(name);
  fireEvent.click(menuItem(item));
}

// The open dialog with this title (a closing one may still be in the page).
async function dialog(title: string) {
  const found = await waitFor(() => {
    endMotion();
    const open = screen
      .queryAllByRole("dialog")
      .find((el) => within(el).queryAllByText(title).length > 0);
    expect(open).toBeDefined();
    return open!;
  });
  return within(found);
}

async function dialogCloses(title: string) {
  await until(() =>
    expect(
      screen
        .queryAllByRole("dialog")
        .find((el) => within(el).queryAllByText(title).length > 0),
    ).toBeUndefined(),
  );
}

function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

const notices = () =>
  [...document.querySelectorAll(".ant-notification-notice")].map(
    (el) => el.textContent ?? "",
  );

async function notice(text: string) {
  await waitFor(() =>
    expect(notices().some((entry) => entry.includes(text))).toBe(true),
  );
}

const body = (api: Api, key: string) => api.called(key).at(-1)?.body;

function row(api: Api, id: string) {
  return api.state.categories.find((entry) => entry.id === id)!;
}

// What rc-tree hands Ant Design's `onDrop`, read from rc-tree 5.13.1
// (`calcDropPosition` in es/util.js, `onNodeDrop` in es/Tree.js). `node` is not
// the node under the pointer but the "abstract drop node" it works out; `pos`
// is its path ("0-1-0": the root of the tree is "0", then an index per level).
// `dropToGap` is `state.dropPosition !== 0` and `dropPosition` is that state
// (-1, 0 or 1) plus the last index of `node.pos`. `node.expanded` is whether
// the node is in the controlled `expandedKeys` (the page keeps leaves in it
// too). A drop onto the dragged node or into its own subtree never reaches
// `onDrop`: rc-tree resets the drag state. With `allowDrop` a refused place
// does not either. The shapes, in the seed's tree:
//
//   place                             node            dropToGap  dropPosition
//   onto a leaf                       the leaf        false      its index
//     (the pointer far right of it)   (expanded: true, no children)
//   onto a collapsed parent           the parent      false      its index
//                                     (expanded: false)
//   the first-child gap of an         the parent      false      its index
//     expanded parent                 (expanded: true, has children; the
//                                     line is drawn above its first child)
//   the gap below a node              the node        true       its index + 1
//     (also below a last child,       (a parent too, when the pointer moved
//     pointer moved left: its parent)  left from its last child)
//   the gap above the first root      the first root  true       -1
//
// Nothing else is emitted: the gap above any other node is the gap below the
// one before it (or the first-child gap of its parent).
type Landing =
  | { kind: "onto"; target: string; pos: string; expanded: boolean }
  | { kind: "below"; target: string; pos: string }
  | { kind: "aboveFirstRoot"; target: string; pos: string };

function drop(dragged: string, landing: Landing) {
  const last = Number(landing.pos.split("-").at(-1));
  const info = {
    onto: { dropToGap: false, dropPosition: last },
    below: { dropToGap: true, dropPosition: last + 1 },
    aboveFirstRoot: { dropToGap: true, dropPosition: last - 1 },
  }[landing.kind];
  const expanded = landing.kind === "onto" ? landing.expanded : true;
  act(() => {
    treeProps().onDrop!({
      event: {} as never,
      node: { key: landing.target, pos: landing.pos, expanded } as never,
      dragNode: { key: dragged } as never,
      dragNodesKeys: [dragged],
      ...info,
    });
  });
}

// The paths of the seed's tree, with every branch expanded.
const at = {
  clothing: "0-0",
  tops: "0-0-0",
  tshirts: "0-0-0-0",
  bottoms: "0-0-1",
  accessories: "0-1",
  bags: "0-1-0",
  hats: "0-1-1",
};

const onto = (target: keyof typeof at, expanded = true): Landing => ({
  kind: "onto",
  target: cat[target],
  pos: at[target],
  expanded,
});
const below = (target: keyof typeof at): Landing => ({
  kind: "below",
  target: cat[target],
  pos: at[target],
});

// The drop `allowDrop` of the page's Tree is asked about: rc-tree asks for
// `inside` (0) and `beside` (1) a node.
const allowed = (dragged: string, target: string, dropPosition: -1 | 0 | 1) =>
  treeProps().allowDrop!({
    dragNode: { key: dragged },
    dropNode: { key: target },
    dropPosition,
  });

// A fifth level: Level 4 under T-Shirts (depth 4).
function addLevelFour(api: Api) {
  api.state.categories.push({
    id: "0194a8f0-0000-7000-8000-0000000000e4",
    name: "Level 4",
    parent_id: cat.tshirts,
    position: 0,
    version: 1,
    created_at: "2026-12-01T08:00:00Z",
    updated_at: "2026-12-01T08:00:00Z",
  });
}

async function signInAgain() {
  fireEvent.change(await screen.findByLabelText("Email"), {
    target: { value: user.email },
  });
  fireEvent.change(screen.getByLabelText("Password"), {
    target: { value: password },
  });
  fireEvent.click(screen.getByRole("button", { name: "Sign in" }));
}

describe("categories", () => {
  let api: Api;

  beforeEach(() => {
    resetSession();
    tree.props = undefined;
    api = installFakeApi({ signedIn: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  describe("tree", () => {
    it("shows the whole tree in order, with the products of each whole branch", async () => {
      await openPage();

      expect(order()).toEqual(original);
      const rowOf = (name: string) =>
        screen.getByText(name).closest(".backroom-category-row")!;
      // A parent shows the total of its branch; the API counts direct
      // products (T-Shirts 3, Tops 1, Bottoms 1, Bags 1).
      expect(rowOf("Clothing")).toHaveTextContent("5 products");
      expect(rowOf("Tops")).toHaveTextContent("4 products");
      // A leaf shows its own.
      expect(rowOf("T-Shirts")).toHaveTextContent("3 products");
      expect(rowOf("Bottoms")).toHaveTextContent("1 product");
      expect(rowOf("Bottoms")).not.toHaveTextContent("1 products");
      expect(rowOf("Accessories")).toHaveTextContent("1 product");
      // Nothing is said for no products, not even "0".
      expect(rowOf("Hats")).toHaveTextContent(/^Hats$/);
      expect(
        screen.getByRole("tree", { name: "Categories" }),
      ).toBeInTheDocument();
      expect(
        screen.getByRole("button", { name: "New category" }),
      ).toBeInTheDocument();
    });

    it("is reached from the menu and has one page heading in one main landmark", async () => {
      renderAt("/");
      fireEvent.click(await screen.findByRole("link", { name: "Categories" }));
      await screen.findByText("T-Shirts");

      expect(window.location.pathname).toBe("/b/BKK/categories");
      expect(screen.getAllByRole("main")).toHaveLength(1);
      expect(
        within(screen.getByRole("main")).getAllByRole("heading", { level: 2 }),
      ).toHaveLength(1);
    });

    it("asks for the tree once, even when the page is mounted twice", async () => {
      renderAt("/categories", true);
      await screen.findByText("T-Shirts");

      const done = api.fetchMock.mock.calls.filter(
        ([url, init]) =>
          String(url) === `${base}/tree` && !init?.signal?.aborted,
      );
      expect(done).toHaveLength(1);
    });

    it("shows only the empty state, with one New category button, when there are none", async () => {
      api.state.categories = [];
      renderAt("/categories");

      expect(await screen.findByText("No categories yet.")).toBeInTheDocument();
      expect(
        screen.getAllByRole("button", { name: "New category" }),
      ).toHaveLength(1);
      expect(screen.queryByRole("tree")).not.toBeInTheDocument();
    });

    it("creates the first category from the empty state", async () => {
      api.state.categories = [];
      renderAt("/categories");
      await screen.findByText("No categories yet.");
      fireEvent.click(screen.getByRole("button", { name: "New category" }));

      const form = await dialog("New category");
      type(form.getByLabelText("Name"), "Shoes");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await screen.findByRole("tree");
      expect(order()).toEqual(["Shoes"]);
      expect(screen.queryByText("No categories yet.")).not.toBeInTheDocument();
    });

    it("shows a load failure with Retry, and Retry loads again", async () => {
      api.on(treeKey, () => apiError(500, "internal server error"));
      renderAt("/categories");

      expect(
        await screen.findByText("Could not load categories."),
      ).toBeInTheDocument();
      expect(screen.queryByRole("tree")).not.toBeInTheDocument();
      expect(document.body.textContent).not.toContain("internal server error");

      api.off(treeKey);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await screen.findByText("T-Shirts");
      expect(
        screen.queryByText("Could not load categories."),
      ).not.toBeInTheDocument();
    });

    it("says the server cannot be reached when it does not answer", async () => {
      api.on(treeKey, () => {
        throw new TypeError("Failed to fetch");
      });
      renderAt("/categories");

      expect(
        await screen.findByText(
          "Cannot reach the server. Check your connection.",
        ),
      ).toBeInTheDocument();
    });

    it("keeps the tree on screen, with the alert above it, when a reload fails", async () => {
      await openPage();
      // The move is accepted; reading the tree again then fails.
      api.on(treeKey, () => apiError(500, "internal server error"));
      await choose("Bottoms", "Move up");

      expect(
        await screen.findByText("Could not load categories."),
      ).toBeInTheDocument();
      expect(order()).toEqual([
        "Clothing",
        "Bottoms",
        "Tops",
        "T-Shirts",
        "Accessories",
        "Bags",
        "Hats",
      ]);
      // Retry reads it again; the alert goes and the tree stays.
      api.off(treeKey);
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() =>
        expect(
          screen.queryByText("Could not load categories."),
        ).not.toBeInTheDocument(),
      );
      expect(order()[1]).toBe("Bottoms");
    });

    it("collapses and expands a branch, and keeps it collapsed after a change", async () => {
      await openPage();
      const switcher = within(
        screen.getByText("Clothing").closest("[role=treeitem]") as HTMLElement,
      ).getByRole("img", { name: "caret-down" });
      fireEvent.click(switcher);
      await waitFor(() =>
        expect(order()).toEqual(["Clothing", "Accessories", "Bags", "Hats"]),
      );

      await choose("Hats", "Move up");
      await waitFor(() => expect(row(api, cat.hats).position).toBe(0));
      await waitFor(() =>
        expect(order()).toEqual(["Clothing", "Accessories", "Hats", "Bags"]),
      );
    });
  });

  describe("create", () => {
    it("opens with the cursor in Name, and creates a root as the last one", async () => {
      await openPage();
      fireEvent.click(screen.getByRole("button", { name: "New category" }));

      const form = await dialog("New category");
      await until(() => expect(form.getByLabelText("Name")).toHaveFocus());
      type(form.getByLabelText("Name"), "  Shoes ");
      fireEvent.click(form.getByRole("button", { name: "Cancel" }));
      await dialogCloses("New category");
      expect(api.called(`POST ${base}`)).toHaveLength(0);

      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const again = await dialog("New category");
      expect(again.getByLabelText("Name")).toHaveValue("");
      type(again.getByLabelText("Name"), "  Shoes ");
      fireEvent.click(again.getByRole("button", { name: "Save" }));

      await notice("Category created.");
      expect(body(api, `POST ${base}`)).toEqual({ name: "Shoes" });
      await waitFor(() => expect(order()).toEqual([...original, "Shoes"]));
      await dialogCloses("New category");
      expect(
        screen.getByRole("button", { name: "New category" }),
      ).toHaveFocus();
    });

    it("creates a subcategory as the last child of its parent", async () => {
      await openPage();
      await choose("Accessories", "Add subcategory");

      const form = await dialog("New subcategory of Accessories");
      type(form.getByLabelText("Name"), "Belts");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Category created.");
      expect(body(api, `POST ${base}`)).toEqual({
        name: "Belts",
        parent_id: cat.accessories,
      });
      await waitFor(() =>
        expect(order()).toEqual([
          "Clothing",
          "Tops",
          "T-Shirts",
          "Bottoms",
          "Accessories",
          "Bags",
          "Hats",
          "Belts",
        ]),
      );
      expect(row(api, cat.accessories).position).toBe(1);
      await dialogCloses("New subcategory of Accessories");
      await waitFor(() => expect(more("Accessories")).toHaveFocus());
    });

    it("shows a new child under a branch the user had collapsed", async () => {
      await openPage();
      const switcher = within(
        screen
          .getByText("Accessories")
          .closest("[role=treeitem]") as HTMLElement,
      ).getByRole("img", { name: "caret-down" });
      fireEvent.click(switcher);
      await waitFor(() =>
        expect(screen.queryByText("Bags")).not.toBeInTheDocument(),
      );

      await choose("Accessories", "Add subcategory");
      const form = await dialog("New subcategory of Accessories");
      type(form.getByLabelText("Name"), "Belts");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(await screen.findByText("Belts")).toBeInTheDocument();
    });

    it("asks for a name, and refuses one over 100 characters, without a request", async () => {
      await openPage();
      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const form = await dialog("New category");

      fireEvent.click(form.getByRole("button", { name: "Save" }));
      expect(await form.findByText("Name is required.")).toBeInTheDocument();
      type(form.getByLabelText("Name"), "   ");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      expect(await form.findByText("Name is required.")).toBeInTheDocument();

      type(form.getByLabelText("Name"), "a".repeat(101));
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      expect(
        await form.findByText("Name must be at most 100 characters."),
      ).toBeInTheDocument();
      expect(api.called(`POST ${base}`)).toHaveLength(0);
    });

    it("counts the trimmed name: 100 characters and a trailing space are accepted, as the API does", async () => {
      await openPage();
      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const form = await dialog("New category");
      type(form.getByLabelText("Name"), `${"a".repeat(100)} `);
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Category created.");
      expect(body(api, `POST ${base}`)).toEqual({ name: "a".repeat(100) });
    });

    it("saves on Enter, but not while an input method is composing", async () => {
      await openPage();
      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const form = await dialog("New category");
      const name = form.getByLabelText("Name");
      type(name, "Shoes");

      fireEvent.keyDown(name, { key: "Enter", isComposing: true });
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(api.called(`POST ${base}`)).toHaveLength(0);

      fireEvent.keyDown(name, { key: "Enter" });
      await notice("Category created.");
      expect(api.called(`POST ${base}`)).toHaveLength(1);
    });

    it("puts the API's message about the name on the field and keeps the dialog", async () => {
      await openPage();
      api.on(`POST ${base}`, () =>
        apiError(422, "Validation failed", {
          name: ["contains an invalid character"],
        }),
      );
      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const form = await dialog("New category");
      type(form.getByLabelText("Name"), "Shoes");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("Contains an invalid character."),
      ).toBeInTheDocument();
      expect(order()).toEqual(original);

      // The message goes when the name changes, and before the next save.
      type(form.getByLabelText("Name"), "Shoes 2");
      await waitFor(() =>
        expect(
          form.queryByText("Contains an invalid character."),
        ).not.toBeInTheDocument(),
      );
    });

    it("tells the user when the parent is no longer there, and closes the dialog", async () => {
      await openPage();
      api.on(`POST ${base}`, () =>
        apiError(422, "Validation failed", { parent_id: ["does not exist"] }),
      );
      await choose("Hats", "Add subcategory");
      const form = await dialog("New subcategory of Hats");
      type(form.getByLabelText("Name"), "Caps");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Could not create category");
      await notice("Does not exist.");
      await dialogCloses("New subcategory of Hats");
    });

    it("disables Add subcategory at the fourth level, and says why in the item", async () => {
      addLevelFour(api);
      await openPage();
      await openMenu("Level 4");

      const item = menuItem("Add subcategory");
      expect(item).toHaveAttribute("aria-disabled", "true");
      // The reason is a line of the item, not a tooltip on hover.
      expect(
        within(item).getByText(
          "Categories can be nested 4 levels deep at most.",
        ),
      ).toBeInTheDocument();
      fireEvent.mouseEnter(within(item).getByText("Add subcategory"));
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(document.querySelector(".ant-tooltip")).toBeNull();
      fireEvent.click(item);
      expect(
        screen.queryByText("New subcategory of Level 4"),
      ).not.toBeInTheDocument();

      // One level up it is allowed, and says nothing.
      await closeMenu();
      await openMenu("T-Shirts");
      expect(menuItem("Add subcategory")).toHaveAttribute(
        "aria-disabled",
        "false",
      );
      expect(menuItem("Add subcategory")).toHaveTextContent(
        /^Add subcategory$/,
      );
    });

    it("shows the API's message for a 403 and keeps the user signed in", async () => {
      await openPage();
      api.on(`POST ${base}`, () => apiError(403, "invalid csrf token"));
      fireEvent.click(screen.getByRole("button", { name: "New category" }));
      const form = await dialog("New category");
      type(form.getByLabelText("Name"), "Shoes");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Could not create category");
      await notice("Invalid csrf token.");
      expect(window.location.pathname).toBe("/b/BKK/categories");
    });
  });

  describe("rename", () => {
    async function startRename(name: string, to: string) {
      await choose(name, "Rename");
      const form = await dialog("Rename category");
      expect(form.getByLabelText("Name")).toHaveValue(name);
      type(form.getByLabelText("Name"), to);
      return form;
    }

    it("shows the new name before the API has answered, and saves with the version", async () => {
      await openPage();
      const release = api.hold(renameKey(cat.bags));
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      // The request is on its way and the answer is held back.
      await waitFor(() =>
        expect(api.called(renameKey(cat.bags))).toHaveLength(1),
      );
      expect(order()).toContain("Handbags");
      expect(order()).not.toContain("Bags");
      expect(notices().join()).not.toContain("Category renamed.");
      expect(row(api, cat.bags).name).toBe("Bags");

      release();
      await notice("Category renamed.");
      expect(body(api, renameKey(cat.bags))).toEqual({
        name: "Handbags",
        version: 1,
      });
      await dialogCloses("Rename category");
      expect(order()).toContain("Handbags");
      await waitFor(() => expect(more("Handbags")).toHaveFocus());
    });

    it("sends nothing when the name did not change", async () => {
      await openPage();
      await choose("Bags", "Rename");
      const form = await dialog("Rename category");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await dialogCloses("Rename category");
      expect(api.called(renameKey(cat.bags))).toHaveLength(0);
    });

    it("goes back to the old name and says why once, on the field, when the API refuses the name", async () => {
      await openPage();
      api.on(renameKey(cat.bags), () =>
        apiError(422, "Validation failed", {
          name: ["contains an invalid character"],
        }),
      );
      const trees = api.called(treeKey).length;
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("Contains an invalid character."),
      ).toBeInTheDocument();
      await waitFor(() =>
        expect(api.called(treeKey).length).toBeGreaterThan(trees),
      );
      expect(order()).toEqual(original);
      expect(order()).not.toContain("Handbags");
      // The field is the only message: nothing in a notification as well.
      expect(notices()).toEqual([]);
    });

    it("says it once, in the dialog, on a 409: no notification", async () => {
      await openPage();
      row(api, cat.bags).version = 2; // changed by someone else
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("This category was changed by someone else."),
      ).toBeInTheDocument();
      await new Promise((resolve) => setTimeout(resolve, 50));
      expect(notices()).toEqual([]);
    });

    it("says it in a notification and closes the dialog on a 403", async () => {
      await openPage();
      api.on(renameKey(cat.bags), () => apiError(403, "forbidden"));
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Could not rename category");
      await notice("You do not have permission to do this.");
      await dialogCloses("Rename category");
      await waitFor(() => expect(order()).toEqual(original));
    });

    it("says it in a notification and closes the dialog when the server cannot be reached", async () => {
      await openPage();
      api.on(renameKey(cat.bags), () => {
        throw new TypeError("Failed to fetch");
      });
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("Could not rename category");
      await dialogCloses("Rename category");
    });

    it("says inside the dialog that someone else changed the category, and Reload fills the form again", async () => {
      await openPage();
      // Someone else renamed it, after this page read the tree.
      row(api, cat.bags).name = "Satchels";
      row(api, cat.bags).version = 2;
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      expect(
        await form.findByText("This category was changed by someone else."),
      ).toBeInTheDocument();
      expect(
        form.getByText(
          "Reload to see the latest version. Your unsaved changes will be lost.",
        ),
      ).toBeInTheDocument();
      // The tree is the server's again, and the typing is kept until Reload.
      await waitFor(() => expect(order()).toContain("Satchels"));
      expect(form.getByLabelText("Name")).toHaveValue("Handbags");

      fireEvent.click(form.getByRole("button", { name: "Reload" }));
      await waitFor(() =>
        expect(form.getByLabelText("Name")).toHaveValue("Satchels"),
      );
      expect(
        form.queryByText("This category was changed by someone else."),
      ).not.toBeInTheDocument();

      type(form.getByLabelText("Name"), "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));
      await notice("Category renamed.");
      expect(body(api, renameKey(cat.bags))).toEqual({
        name: "Handbags",
        version: 2,
      });
    });

    it("closes with a message when the category is gone", async () => {
      await openPage();
      api.state.categories = api.state.categories.filter(
        (entry) => entry.id !== cat.bags,
      );
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await notice("This category no longer exists.");
      await dialogCloses("Rename category");
      await waitFor(() => expect(order()).not.toContain("Bags"));
    });

    it("ends at the login page when the rename answers 401", async () => {
      await openPage();
      api.on(renameKey(cat.bags), () => {
        api.state.signedIn = false;
        return apiError(401, "authentication required");
      });
      const form = await startRename("Bags", "Handbags");
      fireEvent.click(form.getByRole("button", { name: "Save" }));

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.location.pathname + window.location.search).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fcategories/,
      );
    });
  });

  describe("move up and down", () => {
    it("moves up one place: the order changes at once and the right position is sent", async () => {
      await openPage();
      const release = api.hold(moveKey(cat.bottoms));
      await choose("Bottoms", "Move up");

      await waitFor(() =>
        expect(api.called(moveKey(cat.bottoms))).toHaveLength(1),
      );
      expect(order()).toEqual([
        "Clothing",
        "Bottoms",
        "Tops",
        "T-Shirts",
        "Accessories",
        "Bags",
        "Hats",
      ]);
      expect(row(api, cat.bottoms).position).toBe(1); // the server has not moved it yet

      release();
      await waitFor(() => expect(row(api, cat.bottoms).position).toBe(0));
      expect(body(api, moveKey(cat.bottoms))).toEqual({
        parent_id: cat.clothing,
        position: 0,
        version: 1,
      });
      expect(notices()).toEqual([]);
      await waitFor(() => expect(more("Bottoms")).toHaveFocus());
      expect(order()[1]).toBe("Bottoms");
    });

    it("moves down one place among the roots", async () => {
      await openPage();
      await choose("Clothing", "Move down");

      await waitFor(() => expect(row(api, cat.clothing).position).toBe(1));
      expect(body(api, moveKey(cat.clothing))).toEqual({
        parent_id: null,
        position: 1,
        version: 1,
      });
      await waitFor(() =>
        expect(order()).toEqual([
          "Accessories",
          "Bags",
          "Hats",
          "Clothing",
          "Tops",
          "T-Shirts",
          "Bottoms",
        ]),
      );
      await waitFor(() => expect(more("Clothing")).toHaveFocus());
    });

    it("disables Move up on the first sibling and Move down on the last", async () => {
      await openPage();
      for (const [name, item, disabled] of [
        ["Clothing", "Move up", true],
        ["Clothing", "Move down", false],
        ["Accessories", "Move down", true],
        ["Tops", "Move up", true],
        ["Bottoms", "Move down", true],
        ["Bottoms", "Move up", false],
        ["T-Shirts", "Move up", true],
        ["T-Shirts", "Move down", true],
        ["Hats", "Move down", true],
      ] as const) {
        await openMenu(name);
        expect(menuItem(item)).toHaveAttribute(
          "aria-disabled",
          String(disabled),
        );
        await closeMenu();
      }
      expect(api.called(moveKey(cat.tops))).toHaveLength(0);
    });

    it("does not send a move from a disabled item", async () => {
      await openPage();
      await openMenu("Tops");
      fireEvent.click(menuItem("Move up"));
      await new Promise((resolve) => setTimeout(resolve, 50));

      expect(api.called(moveKey(cat.tops))).toHaveLength(0);
      expect(order()).toEqual(original);
    });

    it("puts the order back, refetches and says why when the API refuses the move", async () => {
      await openPage();
      api.on(moveKey(cat.bottoms), () =>
        apiError(422, "Validation failed", {
          parent_id: ["would nest categories more than 4 levels deep"],
        }),
      );
      const trees = api.called(treeKey).length;
      await choose("Bottoms", "Move up");

      await notice("Could not move category");
      await notice("Would nest categories more than 4 levels deep.");
      expect(order()).toEqual(original);
      await waitFor(() =>
        expect(api.called(treeKey).length).toBeGreaterThan(trees),
      );
    });

    it("says someone else changed it on a 409, and shows the server's tree", async () => {
      await openPage();
      row(api, cat.tops).version = 2; // changed by someone else
      await choose("Tops", "Move down");

      await notice("Could not move category");
      await notice("This category was changed by someone else.");
      await waitFor(() => expect(order()).toEqual(original));
      expect(row(api, cat.tops).position).toBe(0);
    });

    it("shows the API's message for a 403", async () => {
      await openPage();
      api.on(moveKey(cat.bottoms), () => apiError(403, "forbidden"));
      await choose("Bottoms", "Move up");

      await notice("Could not move category");
      await notice("You do not have permission to do this.");
      expect(order()).toEqual(original);
    });

    it("says why an item is disabled in the item, and only for a reason that is true", async () => {
      addLevelFour(api);
      await openPage();
      const reasons = [
        ["Tops", "Move up", "Already first."],
        ["Bottoms", "Move down", "Already last."],
        [
          "Level 4",
          "Add subcategory",
          "Categories can be nested 4 levels deep at most.",
        ],
        ["Clothing", "Delete", "Remove its subcategories and products first."],
      ] as const;
      for (const [name, item, reason] of reasons) {
        await openMenu(name);
        expect(menuItem(item)).toHaveAttribute("aria-disabled", "true");
        // In the item's name, so a screen reader says it with the item.
        expect(menuItem(item)).toHaveAccessibleName(`${item} ${reason}`);
        await closeMenu();
      }
      // An item that is enabled says nothing.
      await openMenu("Bottoms");
      expect(menuItem("Move up")).toHaveAccessibleName("Move up");
      await closeMenu();
      expect(document.querySelector(".ant-tooltip")).toBeNull();
    });

    describe("while a change is in flight", () => {
      const disabledNow = (item: string) =>
        menuItem(item).getAttribute("aria-disabled") === "true";

      it("disables what would start another change, on every node, and says nothing about why", async () => {
        await openPage();
        const release = api.hold(moveKey(cat.bottoms));
        await choose("Bottoms", "Move up");
        await waitFor(() =>
          expect(api.called(moveKey(cat.bottoms))).toHaveLength(1),
        );

        // Hats can be renamed, moved up and deleted when nothing is pending.
        await openMenu("Hats");
        for (const item of ["Rename", "Move up", "Move to…", "Delete"]) {
          expect(disabledNow(item), item).toBe(true);
        }
        // The last one is "Already last", but not now: no reason is given.
        expect(menuItem("Move down")).toHaveAccessibleName("Move down");
        // Adding is not a change of an existing category.
        expect(disabledNow("Add subcategory")).toBe(false);
        fireEvent.click(menuItem("Move up"));
        await new Promise((resolve) => setTimeout(resolve, 50));
        expect(api.called(moveKey(cat.hats))).toHaveLength(0);
        await closeMenu();
        await openMenu("Bags");
        expect(disabledNow("Move down")).toBe(true);
        await closeMenu();
        expect(treeProps().draggable).toBe(false);

        release();
        await waitFor(() => expect(row(api, cat.bottoms).position).toBe(0));
        await waitFor(() => expect(more("Bottoms")).toHaveFocus());
        await openMenu("Hats");
        for (const item of ["Rename", "Move up", "Move to…", "Delete"]) {
          expect(disabledNow(item), item).toBe(false);
        }
        expect(disabledNow("Move down")).toBe(true);
        expect(menuItem("Move down")).toHaveAccessibleName(
          "Move down Already last.",
        );
        await closeMenu();
        expect(treeProps().draggable).toBeTruthy();
      });

      it("sends no second move for a drop that arrives while one is in flight", async () => {
        await openPage();
        const release = api.hold(moveKey(cat.bottoms));
        await choose("Bottoms", "Move up");
        await waitFor(() =>
          expect(api.called(moveKey(cat.bottoms))).toHaveLength(1),
        );
        drop(cat.hats, below("clothing"));
        await new Promise((resolve) => setTimeout(resolve, 50));
        expect(api.called(moveKey(cat.hats))).toHaveLength(0);

        release();
        await waitFor(() => expect(row(api, cat.bottoms).position).toBe(0));
      });

      it("keeps Save loading in an open rename dialog, and sends one request however often it is pressed", async () => {
        await openPage();
        const release = api.hold(renameKey(cat.bags));
        await choose("Bags", "Rename");
        const form = await dialog("Rename category");
        type(form.getByLabelText("Name"), "Handbags");
        const save = form.getByRole("button", { name: "Save" });
        fireEvent.click(save);
        await waitFor(() =>
          expect(api.called(renameKey(cat.bags))).toHaveLength(1),
        );

        expect(save).toHaveClass("ant-btn-loading");
        fireEvent.click(save);
        fireEvent.keyDown(form.getByLabelText("Name"), { key: "Enter" });
        // Another node's menu is disabled behind the dialog too.
        await openMenu("Hats");
        expect(disabledNow("Rename")).toBe(true);
        expect(disabledNow("Delete")).toBe(true);
        await closeMenu();
        await new Promise((resolve) => setTimeout(resolve, 50));
        expect(api.called(renameKey(cat.bags))).toHaveLength(1);

        release();
        await notice("Category renamed.");
        await dialogCloses("Rename category");
        await openMenu("Hats");
        expect(disabledNow("Rename")).toBe(false);
      });

      it("shows Save loading in an open rename dialog when another change starts behind it", async () => {
        await openPage();
        await choose("Bags", "Rename");
        const form = await dialog("Rename category");
        const save = form.getByRole("button", { name: "Save" });
        expect(save).not.toHaveClass("ant-btn-loading");

        const release = api.hold(moveKey(cat.bottoms));
        drop(cat.bottoms, {
          kind: "aboveFirstRoot",
          target: cat.clothing,
          pos: at.clothing,
        });
        await waitFor(() =>
          expect(api.called(moveKey(cat.bottoms))).toHaveLength(1),
        );
        await waitFor(() => expect(save).toHaveClass("ant-btn-loading"));
        release();
        await waitFor(() => expect(save).not.toHaveClass("ant-btn-loading"));
      });

      it("does not close the move dialog on Move while another change is in flight", async () => {
        await openPage();
        await choose("Bags", "Move to…");
        const form = await dialog("Move “Bags”");
        fireEvent.mouseDown(form.getByRole("combobox"));
        await waitFor(() =>
          expect(document.querySelector(".ant-select-tree")).not.toBeNull(),
        );
        fireEvent.click(
          [...document.querySelectorAll(".ant-select-tree-title")].find(
            (el) => el.textContent === "Top level",
          )!,
        );
        const release = api.hold(moveKey(cat.bottoms));
        drop(cat.bottoms, {
          kind: "aboveFirstRoot",
          target: cat.clothing,
          pos: at.clothing,
        });
        await waitFor(() =>
          expect(api.called(moveKey(cat.bottoms))).toHaveLength(1),
        );

        const move = form.getByRole("button", { name: /Move$/ });
        await waitFor(() => expect(move).toHaveClass("ant-btn-loading"));
        fireEvent.click(move);
        await new Promise((resolve) => setTimeout(resolve, 50));
        endMotion(); // a dialog that was told to close would be gone now
        await new Promise((resolve) => setTimeout(resolve, 50));
        // Pressing it did nothing, visibly: the dialog is still there, and no
        // second request left.
        expect(
          screen.getByRole("dialog", { name: "Move “Bags”" }),
        ).toBeInTheDocument();
        expect(api.called(moveKey(cat.bags))).toHaveLength(0);
        release();
      });

      it("keeps Move loading in the move dialog, and sends one request however often it is pressed", async () => {
        await openPage();
        const release = api.hold(moveKey(cat.bags));
        await choose("Bags", "Move to…");
        const form = await dialog("Move “Bags”");
        fireEvent.mouseDown(form.getByRole("combobox"));
        await waitFor(() =>
          expect(document.querySelector(".ant-select-tree")).not.toBeNull(),
        );
        fireEvent.click(
          [...document.querySelectorAll(".ant-select-tree-title")].find(
            (el) => el.textContent === "Top level",
          )!,
        );
        const move = form.getByRole("button", { name: "Move" });
        fireEvent.click(move);
        fireEvent.click(move);
        await waitFor(() =>
          expect(api.called(moveKey(cat.bags))).toHaveLength(1),
        );
        expect(move).toHaveClass("ant-btn-loading");
        fireEvent.click(move);
        await new Promise((resolve) => setTimeout(resolve, 50));
        expect(api.called(moveKey(cat.bags))).toHaveLength(1);

        release();
        await waitFor(() => expect(row(api, cat.bags).parent_id).toBeNull());
      });
    });

    it("ends at the login page when the move answers 401", async () => {
      await openPage();
      api.on(moveKey(cat.bottoms), () => {
        api.state.signedIn = false;
        return apiError(401, "authentication required");
      });
      await choose("Bottoms", "Move up");

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.location.pathname + window.location.search).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fcategories/,
      );
      expect(
        screen.queryByText("Could not move category"),
      ).not.toBeInTheDocument();
    });
  });

  describe("move to", () => {
    // The TreeSelect's options by name, in the open list.
    function option(name: string) {
      const title = [
        ...document.querySelectorAll(".ant-select-tree-title"),
      ].find((el) => el.textContent === name);
      expect(title, `option ${name}`).toBeDefined();
      return title!;
    }

    const disabled = (name: string) =>
      option(name).closest(".ant-select-tree-treenode-disabled") !== null;

    async function openPicker(form: ReturnType<typeof within>) {
      fireEvent.mouseDown(form.getByRole("combobox"));
      await waitFor(() =>
        expect(document.querySelector(".ant-select-tree")).not.toBeNull(),
      );
    }

    it("disables the category itself, what is under it and the parents that are too deep", async () => {
      await openPage();
      await choose("Clothing", "Move to…");
      const form = await dialog("Move “Clothing”");
      await openPicker(form);

      expect(disabled("Top level")).toBe(false);
      expect(disabled("Accessories")).toBe(false); // depth 1 + 3 levels = 4
      expect(disabled("Clothing")).toBe(true); // itself
      expect(disabled("Tops")).toBe(true); // under it
      expect(disabled("T-Shirts")).toBe(true);
      expect(disabled("Bottoms")).toBe(true);
      expect(disabled("Bags")).toBe(true); // depth 2 + 3 levels = 5
      expect(disabled("Hats")).toBe(true);
    });

    it("moves to the end of the chosen parent", async () => {
      await openPage();
      await choose("Clothing", "Move to…");
      const form = await dialog("Move “Clothing”");
      // It is at the top level already, so there is nothing to do yet.
      expect(form.getByRole("button", { name: "Move" })).toBeDisabled();
      await openPicker(form);
      fireEvent.click(option("Accessories"));
      expect(form.getByRole("button", { name: "Move" })).toBeEnabled();
      fireEvent.click(form.getByRole("button", { name: "Move" }));

      await dialogCloses("Move “Clothing”");
      await waitFor(() =>
        expect(row(api, cat.clothing).parent_id).toBe(cat.accessories),
      );
      expect(body(api, moveKey(cat.clothing))).toEqual({
        parent_id: cat.accessories,
        position: 2,
        version: 1,
      });
      await waitFor(() =>
        expect(order()).toEqual([
          "Accessories",
          "Bags",
          "Hats",
          "Clothing",
          "Tops",
          "T-Shirts",
          "Bottoms",
        ]),
      );
      await waitFor(() => expect(more("Clothing")).toHaveFocus());
    });

    it("moves to the top level, last among the roots", async () => {
      await openPage();
      await choose("Bags", "Move to…");
      const form = await dialog("Move “Bags”");
      await openPicker(form);
      fireEvent.click(option("Top level"));
      fireEvent.click(form.getByRole("button", { name: "Move" }));

      await waitFor(() => expect(row(api, cat.bags).parent_id).toBeNull());
      expect(body(api, moveKey(cat.bags))).toEqual({
        parent_id: null,
        position: 2,
        version: 1,
      });
      await waitFor(() =>
        expect(order()).toEqual([
          "Clothing",
          "Tops",
          "T-Shirts",
          "Bottoms",
          "Accessories",
          "Hats",
          "Bags",
        ]),
      );
    });

    describe("when nothing but the top level is possible", () => {
      const atRoot =
        "This category and its subcategories are already 4 levels deep, so it cannot be moved under another category.";
      const underOne =
        "This category and its subcategories are already 4 levels deep, so it can only be at the top level.";

      // A single chain, four levels deep: R > A > B > C.
      function chain(api: Api) {
        const id = (n: number) => `0194a8f0-0000-7000-8000-0000000001a${n}`;
        const row = (n: number, name: string, parent: number | null) => ({
          id: id(n),
          name,
          parent_id: parent === null ? null : id(parent),
          position: 0,
          version: 1,
          created_at: "2026-12-01T08:00:00Z",
          updated_at: "2026-12-01T08:00:00Z",
        });
        api.state.categories = [
          row(1, "Chain R", null),
          row(2, "Chain A", 1),
          row(3, "Chain B", 2),
          row(4, "Chain C", 3),
        ];
        api.state.productCounts = {};
      }

      async function openMove(name: string) {
        await screen.findByText("Chain R");
        await choose(name, "Move to…");
        return dialog(`Move “${name}”`);
      }

      it("says a category four levels deep can only be a root, and keeps Move disabled when it is one", async () => {
        addLevelFour(api); // Clothing > Tops > T-Shirts > Level 4
        renderAt("/categories");
        await screen.findByText("Level 4");
        await choose("Clothing", "Move to…");
        const form = await dialog("Move “Clothing”");

        expect(form.getByText(atRoot)).toBeInTheDocument();
        expect(form.queryByText(underOne)).not.toBeInTheDocument();
        expect(form.getByRole("button", { name: "Move" })).toBeDisabled();
      });

      it("says a category that fits nowhere else can only go to the top level, and lets it", async () => {
        chain(api);
        renderAt("/categories");
        const form = await openMove("Chain A");

        expect(form.getByText(underOne)).toBeInTheDocument();
        expect(form.queryByText(atRoot)).not.toBeInTheDocument();
        expect(form.getByRole("button", { name: "Move" })).toBeDisabled();
        fireEvent.mouseDown(form.getByRole("combobox"));
        await waitFor(() =>
          expect(document.querySelector(".ant-select-tree")).not.toBeNull(),
        );
        fireEvent.click(
          [...document.querySelectorAll(".ant-select-tree-title")].find(
            (el) => el.textContent === "Top level",
          )!,
        );
        expect(form.getByRole("button", { name: "Move" })).toBeEnabled();
      });

      it("says nothing when there is somewhere else to go", async () => {
        await openPage();
        await choose("Clothing", "Move to…"); // three levels deep, Accessories takes it
        const form = await dialog("Move “Clothing”");

        expect(form.queryByText(atRoot)).not.toBeInTheDocument();
        expect(form.queryByText(underOne)).not.toBeInTheDocument();
        expect(document.querySelector(".ant-alert")).toBeNull();
      });
    });

    it("cancels without a request, and focus goes back to the button", async () => {
      await openPage();
      await choose("Bags", "Move to…");
      const form = await dialog("Move “Bags”");
      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      await dialogCloses("Move “Bags”");
      expect(api.called(moveKey(cat.bags))).toHaveLength(0);
      await waitFor(() => expect(more("Bags")).toHaveFocus());
    });
  });

  describe("drag and drop", () => {
    // Each test hands `onDrop` one of the shapes rc-tree emits (see `drop`)
    // and asserts the request.
    const moves = (id: string) => api.called(moveKey(id));

    it("is on for a desktop width, with a handle on every row and a line saying how", async () => {
      await openPage();

      expect(
        document.querySelectorAll(".ant-tree-draggable-icon"),
      ).toHaveLength(7);
      expect(
        document.querySelectorAll("[role=treeitem][draggable=true]"),
      ).toHaveLength(7);
      expect(
        screen.getByText(
          "Drag a category by its handle to reorder it, or drop it on another category to nest it.",
        ),
      ).toBeInTheDocument();
    });

    it("onto a leaf makes the dragged category its only child", async () => {
      await openPage();
      drop(cat.tops, onto("hats"));

      await waitFor(() => expect(row(api, cat.tops).parent_id).toBe(cat.hats));
      expect(body(api, moveKey(cat.tops))).toEqual({
        parent_id: cat.hats,
        position: 0,
        version: 1,
      });
    });

    it("onto a collapsed parent makes it the last child", async () => {
      await openPage();
      const switcher = within(
        screen
          .getByText("Accessories")
          .closest("[role=treeitem]") as HTMLElement,
      ).getByRole("img", { name: "caret-down" });
      fireEvent.click(switcher);
      await waitFor(() =>
        expect(screen.queryByText("Bags")).not.toBeInTheDocument(),
      );
      drop(cat.tops, onto("accessories", false));

      await waitFor(() =>
        expect(row(api, cat.tops).parent_id).toBe(cat.accessories),
      );
      expect(body(api, moveKey(cat.tops))).toEqual({
        parent_id: cat.accessories,
        position: 2,
        version: 1,
      });
    });

    it("in the first-child gap of an expanded parent makes it the first child, where the line was drawn", async () => {
      await openPage();
      // The case the review measured: Bottoms dropped under the Accessories
      // row, the line above Bags.
      drop(cat.bottoms, onto("accessories"));

      await waitFor(() =>
        expect(row(api, cat.bottoms).parent_id).toBe(cat.accessories),
      );
      expect(body(api, moveKey(cat.bottoms))).toEqual({
        parent_id: cat.accessories,
        position: 0,
        version: 1,
      });
      await waitFor(() =>
        expect(order().slice(3)).toEqual([
          "Accessories",
          "Bottoms",
          "Bags",
          "Hats",
        ]),
      );
    });

    it("in the first-child gap of its own parent sends nothing: it is already first", async () => {
      await openPage();
      drop(cat.bags, onto("accessories"));
      drop(cat.tops, onto("clothing"));
      await new Promise((resolve) => setTimeout(resolve, 50));

      expect(moves(cat.bags)).toHaveLength(0);
      expect(moves(cat.tops)).toHaveLength(0);
      expect(notices()).toEqual([]);
    });

    it("lets a last child go first of its own parent through the first-child gap", async () => {
      await openPage();
      // Hats dropped between Accessories and Bags.
      drop(cat.hats, onto("accessories"));

      await waitFor(() => expect(row(api, cat.hats).position).toBe(0));
      expect(body(api, moveKey(cat.hats))).toEqual({
        parent_id: cat.accessories,
        position: 0,
        version: 1,
      });
      await waitFor(() =>
        expect(order().slice(4)).toEqual(["Accessories", "Hats", "Bags"]),
      );
    });

    it("shows the new place before the API has answered", async () => {
      await openPage();
      const release = api.hold(moveKey(cat.tops));
      drop(cat.tops, onto("accessories"));

      await waitFor(() =>
        expect(order()).toEqual([
          "Clothing",
          "Bottoms",
          "Accessories",
          "Tops",
          "T-Shirts",
          "Bags",
          "Hats",
        ]),
      );
      expect(row(api, cat.tops).parent_id).toBe(cat.clothing);
      release();
      await waitFor(() =>
        expect(row(api, cat.tops).parent_id).toBe(cat.accessories),
      );
    });

    it("below a node puts it after that node, counting the siblings that stay", async () => {
      await openPage();
      // Bags is first of two. Below Hats, with Bags itself taken out, is 1.
      drop(cat.bags, below("hats"));

      await waitFor(() => expect(row(api, cat.bags).position).toBe(1));
      expect(body(api, moveKey(cat.bags))).toEqual({
        parent_id: cat.accessories,
        position: 1,
        version: 1,
      });
    });

    it("below a node of another parent moves it there", async () => {
      await openPage();
      drop(cat.tops, below("bags"));

      await waitFor(() =>
        expect(row(api, cat.tops).parent_id).toBe(cat.accessories),
      );
      expect(body(api, moveKey(cat.tops))).toEqual({
        parent_id: cat.accessories,
        position: 1,
        version: 1,
      });
    });

    it("below a root, which is how the top level is reached from a branch", async () => {
      await openPage();
      // The pointer moved left under Hats: rc-tree reports Accessories.
      drop(cat.tops, below("accessories"));

      await waitFor(() => expect(row(api, cat.tops).parent_id).toBeNull());
      expect(body(api, moveKey(cat.tops))).toEqual({
        parent_id: null,
        position: 2,
        version: 1,
      });
    });

    it("above the first root makes it the first root", async () => {
      await openPage();
      drop(cat.accessories, {
        kind: "aboveFirstRoot",
        target: cat.clothing,
        pos: at.clothing,
      });

      await waitFor(() => expect(row(api, cat.accessories).position).toBe(0));
      expect(body(api, moveKey(cat.accessories))).toEqual({
        parent_id: null,
        position: 0,
        version: 1,
      });
    });

    it("sends nothing for a drop where the category already is", async () => {
      await openPage();
      drop(cat.bottoms, below("tops")); // right below Tops: where it is
      drop(cat.hats, below("bags")); // right below Bags: where it is
      drop(cat.clothing, below("clothing")); // below itself
      await new Promise((resolve) => setTimeout(resolve, 50));

      expect(
        api.calls.filter(
          (call) => call.method === "POST" && call.path.endsWith("/move"),
        ),
      ).toHaveLength(0);
      expect(notices()).toEqual([]);
    });

    it("says so, and sends nothing, for a drop that would go beyond four levels", async () => {
      await openPage();
      // rc-tree never offers this place (see `allowDrop` below); this is the
      // guard behind it. Clothing has three levels under it.
      drop(cat.clothing, onto("bags", false));

      await notice("Categories can be nested 4 levels deep at most.");
      expect(moves(cat.clothing)).toHaveLength(0);
      expect(order()).toEqual(original);
    });

    it("puts the tree back when the API refuses the drop", async () => {
      await openPage();
      api.on(moveKey(cat.tops), () =>
        apiError(409, "record was changed by someone else"),
      );
      drop(cat.tops, onto("accessories"));

      await notice("This category was changed by someone else.");
      await waitFor(() => expect(order()).toEqual(original));
    });

    describe("allowDrop, which the Tree is given", () => {
      it("refuses a place inside the category's own subtree", async () => {
        await openPage();
        // Inside itself, inside a descendant, beside a descendant.
        expect(allowed(cat.clothing, cat.clothing, 0)).toBe(false);
        expect(allowed(cat.clothing, cat.tops, 0)).toBe(false);
        expect(allowed(cat.clothing, cat.tshirts, 0)).toBe(false);
        expect(allowed(cat.clothing, cat.tshirts, 1)).toBe(false);
        expect(allowed(cat.clothing, cat.bottoms, 1)).toBe(false);
      });

      it("refuses a place that would go beyond four levels, and only that place", async () => {
        addLevelFour(api);
        await openPage();
        const levelFour = "0194a8f0-0000-7000-8000-0000000000e4";
        // Tops has three levels now (T-Shirts, Level 4): inside Bags they
        // would be levels 3 to 5; beside Bags, under Accessories, 2 to 4.
        expect(allowed(cat.tops, cat.bags, 0)).toBe(false);
        expect(allowed(cat.tops, cat.bags, 1)).toBe(true);
        // Inside a fourth-level category is a fifth level; beside it is not.
        expect(allowed(cat.bags, levelFour, 0)).toBe(false);
        expect(allowed(cat.bags, levelFour, 1)).toBe(true);
      });

      it("allows a legal place, inside or beside a node", async () => {
        await openPage();
        expect(allowed(cat.tops, cat.accessories, 0)).toBe(true);
        expect(allowed(cat.tops, cat.hats, 0)).toBe(true);
        expect(allowed(cat.tops, cat.hats, 1)).toBe(true);
        expect(allowed(cat.hats, cat.clothing, -1)).toBe(true);
        // The top level: beside a root.
        expect(allowed(cat.clothing, cat.accessories, 1)).toBe(true);
        expect(allowed(cat.tops, cat.accessories, 1)).toBe(true);
      });
    });
  });

  describe("delete", () => {
    it("is disabled for a category with subcategories or products, and says why in the item", async () => {
      await openPage();
      // Clothing has subcategories and no products of its own; Tops both;
      // Bags a product.
      for (const name of ["Clothing", "Tops", "Bags"]) {
        await openMenu(name);
        const item = menuItem("Delete");
        expect(item).toHaveAttribute("aria-disabled", "true");
        expect(
          within(item).getByText(
            "Remove its subcategories and products first.",
          ),
        ).toBeInTheDocument();
        fireEvent.click(item);
        await closeMenu();
      }
      expect(document.querySelector(".ant-tooltip")).toBeNull();
      expect(screen.queryByText("Delete “Clothing”?")).not.toBeInTheDocument();
      expect(api.calls.filter((call) => call.method === "DELETE")).toHaveLength(
        0,
      );
    });

    it("stays enabled for an empty leaf under a parent whose branch has products", async () => {
      await openPage();
      // Accessories shows 1 product (Bags'), Hats has none of its own.
      expect(
        screen.getByText("Accessories").closest(".backroom-category-row"),
      ).toHaveTextContent("1 product");
      await openMenu("Hats");
      expect(menuItem("Delete")).toHaveAttribute("aria-disabled", "false");
      await closeMenu();
      // And a parent is not enabled by its children's totals being "the same":
      // it is governed by its own children and direct products.
      await openMenu("Accessories");
      expect(menuItem("Delete")).toHaveAttribute("aria-disabled", "true");
    });

    it("puts the focus on Cancel when it asks", async () => {
      await openPage();
      await choose("Hats", "Delete");

      const confirm = await dialog("Delete “Hats”?");
      await until(() =>
        expect(confirm.getByRole("button", { name: "Cancel" })).toHaveFocus(),
      );
      expect(confirm.getByRole("button", { name: "Delete" })).not.toHaveFocus();
    });

    it("asks first, and sends nothing until the user confirms", async () => {
      await openPage();
      await choose("Hats", "Delete");

      const confirm = await dialog("Delete “Hats”?");
      expect(confirm.getByText("This cannot be undone.")).toBeInTheDocument();
      expect(api.called(deleteKey(cat.hats))).toHaveLength(0);
      expect(order()).toContain("Hats");

      fireEvent.click(confirm.getByRole("button", { name: "Cancel" }));
      await dialogCloses("Delete “Hats”?");
      expect(api.called(deleteKey(cat.hats))).toHaveLength(0);
      expect(order()).toContain("Hats");
      await waitFor(() => expect(more("Accessories")).toHaveFocus());
    });

    it("deletes after the confirmation, and the category is gone", async () => {
      await openPage();
      await choose("Hats", "Delete");
      const confirm = await dialog("Delete “Hats”?");
      fireEvent.click(confirm.getByRole("button", { name: "Delete" }));

      await notice("Deleted “Hats”.");
      expect(api.called(deleteKey(cat.hats))).toHaveLength(1);
      await waitFor(() => expect(order()).not.toContain("Hats"));
      expect(order()).toEqual(original.slice(0, 6));
      await dialogCloses("Delete “Hats”?");
    });

    it("says why when the category turned out to be in use, and reads the tree again", async () => {
      await openPage();
      // Someone added a product to Hats after this page read the tree.
      api.state.productCounts[cat.hats] = 2;
      const trees = api.called(treeKey).length;
      await choose("Hats", "Delete");
      const confirm = await dialog("Delete “Hats”?");
      fireEvent.click(confirm.getByRole("button", { name: "Delete" }));

      await notice("Cannot delete category");
      await notice("“Hats” has subcategories or products.");
      await waitFor(() =>
        expect(api.called(treeKey).length).toBeGreaterThan(trees),
      );
      await waitFor(() =>
        expect(
          screen.getByText("Hats").closest(".backroom-category-row"),
        ).toHaveTextContent("2 products"),
      );
    });

    it("refreshes without a word when the category was already gone", async () => {
      await openPage();
      api.state.categories = api.state.categories.filter(
        (entry) => entry.id !== cat.hats,
      );
      await choose("Hats", "Delete");
      const confirm = await dialog("Delete “Hats”?");
      fireEvent.click(confirm.getByRole("button", { name: "Delete" }));

      await waitFor(() => expect(order()).not.toContain("Hats"));
      expect(notices()).toEqual([]);
    });

    it("ends at the login page when the delete answers 401", async () => {
      await openPage();
      api.on(deleteKey(cat.hats), () => {
        api.state.signedIn = false;
        return apiError(401, "authentication required");
      });
      await choose("Hats", "Delete");
      const confirm = await dialog("Delete “Hats”?");
      fireEvent.click(confirm.getByRole("button", { name: "Delete" }));

      await screen.findByRole("button", { name: "Sign in" });
      expect(
        screen.queryByText("Could not delete category"),
      ).not.toBeInTheDocument();
    });
  });

  describe("phone width", () => {
    beforeEach(() => {
      window.innerWidth = 400;
    });

    it("turns dragging off and leaves the menu to move a category", async () => {
      await openPage();

      expect(
        document.querySelectorAll(".ant-tree-draggable-icon"),
      ).toHaveLength(0);
      expect(document.querySelectorAll("[draggable=true]")).toHaveLength(0);
      expect(treeProps().draggable).toBe(false);

      await choose("Bottoms", "Move up");
      await waitFor(() => expect(row(api, cat.bottoms).position).toBe(0));
      expect(order()[1]).toBe("Bottoms");
    });

    it("keeps every row's actions button in view, 40 px tall", async () => {
      await openPage();

      for (const name of original) {
        expect(more(name)).toHaveClass("backroom-touch");
      }
    });
  });

  describe("keyboard", () => {
    it("reaches the tree with Tab and moves through it with the arrow keys", async () => {
      await openPage();
      const input = screen.getByLabelText("for screen reader");

      expect(input).toHaveAttribute("tabindex", "0");
      const active = () =>
        document.querySelector(".ant-tree-treenode-active")?.textContent ?? "";
      input.focus();
      fireEvent.keyDown(input, { key: "ArrowDown", keyCode: 40, which: 40 });
      expect(active()).toContain("Clothing");
      fireEvent.keyDown(input, { key: "ArrowDown", keyCode: 40, which: 40 });
      expect(active()).toContain("Tops");
      fireEvent.keyDown(input, { key: "ArrowUp", keyCode: 38, which: 38 });
      expect(active()).toContain("Clothing");
    });

    it("gives every row an actions button that is a real button, in the tab order", async () => {
      await openPage();

      for (const name of original) {
        const button = more(name);
        expect(button.tagName).toBe("BUTTON");
        expect(button).not.toHaveAttribute("tabindex", "-1");
        expect(button).toHaveAttribute("aria-haspopup", "menu");
      }
      more("Bags").focus();
      expect(more("Bags")).toHaveFocus();
    });

    it("lets the key events of the actions button reach the window, where the dropdown listens for Tab and Escape", async () => {
      await openPage();
      const seen: string[] = [];
      const listen = (event: KeyboardEvent) => seen.push(event.key);
      window.addEventListener("keydown", listen);
      try {
        await openMenu("Bags");
        fireEvent.keyDown(more("Bags"), { key: "Tab", keyCode: 9 });
        fireEvent.keyDown(more("Bags"), { key: "Escape", keyCode: 27 });
      } finally {
        window.removeEventListener("keydown", listen);
      }
      expect(seen).toEqual(["Tab", "Escape"]);
    });

    it("moves into the menu from the keyboard and closes it with Escape, back on the button", async () => {
      await openPage();
      await openMenu("Bags");
      // `autoFocus`: the first enabled item takes the focus (Add subcategory).
      await until(() =>
        expect(
          within(menuElement()!).getByRole("menuitem", {
            name: /^Add subcategory/,
          }),
        ).toHaveFocus(),
      );

      fireEvent.keyDown(document.activeElement!, {
        key: "Escape",
        keyCode: 27,
      });
      await until(() => expect(menuElement()).toBeUndefined());
      expect(more("Bags")).toHaveFocus();
    });

    it("returns focus to the actions button when a dialog closes", async () => {
      await openPage();
      await choose("Bags", "Rename");
      const form = await dialog("Rename category");
      fireEvent.click(form.getByRole("button", { name: "Cancel" }));

      await dialogCloses("Rename category");
      await waitFor(() => expect(more("Bags")).toHaveFocus());
    });
  });

  describe("sider", () => {
    it("draws every resource's icon in the menu's icon slot, so a collapsed sider shows icons only", async () => {
      renderAt("/");
      await screen.findByRole("link", { name: "Categories" });
      const menu = document.querySelector(".ant-layout-sider .ant-menu")!;
      // The classes Ant Design's collapsed menu hides the label next to.
      const items = [...menu.querySelectorAll(".ant-menu-item")];
      expect(items.map((item) => item.textContent)).toEqual([
        "Dashboard",
        "Categories",
        "Products",
        "Stock",
        "Suppliers",
        "Staff",
        "Roles",
      ]);
      for (const item of items) {
        const icon = item.querySelector(":scope > .ant-menu-item-icon");
        expect(icon?.tagName.toLowerCase()).toBe("svg");
        expect(icon?.nextElementSibling).toHaveClass("ant-menu-title-content");
      }

      // Collapse it: Ant Design's menu is then `inline-collapsed`, and the
      // label's span (the sibling after the icon) is what its style hides.
      fireEvent.click(document.querySelector(".ant-layout-sider-trigger")!);
      await waitFor(() =>
        expect(
          document.querySelector(".ant-menu-inline-collapsed"),
        ).not.toBeNull(),
      );
      for (const item of document.querySelectorAll(
        ".ant-menu-inline-collapsed > .ant-menu-item",
      )) {
        expect(
          item.querySelector(":scope > .ant-menu-item-icon"),
        ).not.toBeNull();
        expect(
          item.querySelector(".ant-menu-inline-collapsed-noicon"),
        ).toBeNull();
      }
    });
  });

  describe("session", () => {
    it("ends at the login page when the tree answers 401", async () => {
      api.on(treeKey, () => apiError(401, "authentication required"));
      renderAt("/categories");

      await screen.findByRole("button", { name: "Sign in" });
      expect(window.location.pathname + window.location.search).toMatch(
        /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fcategories/,
      );
      expect(
        screen.queryByText("Could not load categories."),
      ).not.toBeInTheDocument();
    });

    it("shows nothing of the first session before the next one's tree arrives", async () => {
      renderAt("/categories");
      await screen.findByText("T-Shirts");
      fireEvent.click(
        await screen.findByRole("button", { name: /Account menu/ }),
      );
      fireEvent.click(await screen.findByText("Sign out"));
      await screen.findByRole("button", { name: "Sign in" });

      api.state.categories = api.state.categories
        .filter((entry) => entry.id === cat.accessories)
        .map((entry) => ({ ...entry, name: "Second User Shelf" }));
      const release = api.hold(treeKey);
      await signInAgain();
      fireEvent.click(await screen.findByRole("link", { name: "Categories" }));
      await screen.findByRole("heading", { name: "Categories" });
      await new Promise((resolve) => setTimeout(resolve, 100));

      expect(screen.queryByText("Clothing")).not.toBeInTheDocument();
      expect(screen.queryByText("T-Shirts")).not.toBeInTheDocument();
      release();
      expect(await screen.findByText("Second User Shelf")).toBeInTheDocument();
    });
  });
});
