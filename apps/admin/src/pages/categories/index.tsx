import {
  useApiUrl,
  type BaseRecord,
  useCreate,
  useCustom,
  useCustomMutation,
  useDelete,
  useUpdate,
} from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Dropdown,
  Empty,
  Grid,
  Spin,
  Tree,
  Typography,
  type MenuProps,
  type TreeProps,
} from "antd";
import { useMemo, useRef, useState, type ReactNode } from "react";
import type {
  Category,
  CategoryCreate,
  CategoryMove,
  CategoryNode,
  CategoryRename,
} from "../../api";
import {
  failureMessage,
  fieldMessage,
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useAccess } from "../../access";
import { dragHandlePath, Icon, morePath, plusPath } from "../../icons";
import { MoveModal } from "./move-modal";
import { NameModal, type Outcome } from "./name-modal";
import {
  branchProducts,
  childrenOf,
  depthMessage,
  depthOf,
  dropTarget,
  indexTree,
  maxDepth,
  moved,
  placeOf,
  productsText,
  refusal,
  renamed,
  type Drop,
} from "./tree";

const noteKey = "category-error";

const deleteBlocked = "Remove its subcategories and products first.";
const firstText = "Already first.";
const lastText = "Already last.";
const dragHint =
  "Drag a category by its handle to reorder it, or drop it on another category to nest it.";
const conflictText = "This category was changed by someone else.";
const goneText = "This category no longer exists.";

// The dialog on screen, if any.
type Dialog =
  | { kind: "create"; parent: string | null }
  | { kind: "rename"; id: string }
  | { kind: "move"; id: string };

type TreeData = NonNullable<TreeProps["treeData"]>;
type DropInfo = Parameters<NonNullable<TreeProps["onDrop"]>>[0];

function toTreeData(nodes: CategoryNode[]): TreeData {
  return nodes.map((node) => ({
    key: node.id,
    title: node.name,
    children: toTreeData(node.children),
  }));
}

// What the user is told when a rename or a move did not go through: the API's
// reason as a sentence.
function reasonOf(error: RequestError, fields: string[]): string {
  if (error.statusCode === 404) {
    return goneText;
  }
  if (error.statusCode === 409) {
    return conflictText;
  }
  if (error.statusCode === 422) {
    for (const field of fields) {
      const message = fieldMessage(error, field);
      if (message) {
        return message;
      }
    }
  }
  return failureMessage(error, "Try again.");
}

function asRequestError(error: unknown): RequestError {
  return isRequestError(error)
    ? error
    : { statusCode: 0, message: "Network error" };
}

export function CategoriesPage() {
  const { notification, modal } = AntdApp.useApp();
  const apiUrl = useApiUrl();
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  const { mutateAsync: createCategory } = useCreate<
    Category,
    RequestError,
    CategoryCreate
  >();
  const { mutateAsync: renameCategory } = useUpdate<
    Category,
    RequestError,
    CategoryRename
  >();
  const { mutateAsync: moveCategory } = useCustomMutation<
    Category,
    RequestError,
    CategoryMove
  >();
  const { mutateAsync: deleteCategory } = useDelete<Category, RequestError>();
  // What the user may do to a category: a control they may not use is absent.
  // Each item of a row's menu needs its own action; dragging needs `edit`.
  const { can } = useAccess();
  const canCreate = can("categories", "create");
  const canEdit = can("categories", "edit");
  const canDelete = can("categories", "delete");

  // The tree is read as one request, not as a list of rows, so it goes through
  // `useCustom`. A failed load leaves the last tree that loaded in `data`.
  const { query } = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/categories/tree`,
    method: "get",
    queryOptions: { retry: false },
    errorNotification: false,
  });
  const loaded = query.data?.data as unknown as CategoryNode[] | undefined;
  const failure = query.error;

  // A rename or a move shows its result before the API has answered: `overlay`
  // is the tree as it will be, and stands in for the loaded one until the
  // request has settled and the tree has been read again. One change at a
  // time (`busy`), so a rollback is always back to what the server has. While
  // one is in flight everything that would start another is disabled on
  // screen (the menu items, Save, dragging); `inFlight` is the same fact for
  // code that runs before the screen has caught up.
  const [overlay, setOverlay] = useState<CategoryNode[]>();
  const [busy, setBusy] = useState(false);
  const inFlight = useRef(false);
  function begin() {
    inFlight.current = true;
    setBusy(true);
  }
  function end() {
    inFlight.current = false;
    setBusy(false);
  }
  const roots = overlay ?? loaded;
  const index = useMemo(() => indexTree(roots ?? []), [roots]);
  const treeData = useMemo(() => toTreeData(roots ?? []), [roots]);

  const [dialog, setDialog] = useState<Dialog>();
  const newButton = useRef<HTMLButtonElement>(null);

  // Every category starts expanded, and one that appears later (created,
  // moved in, or seen on a reload) too; one the user collapsed stays so.
  const [expanded, setExpanded] = useState<string[]>([]);
  const [seen, setSeen] = useState<string[]>([]);
  const unseen = [...index.nodes.keys()].filter((id) => !seen.includes(id));
  if (unseen.length > 0) {
    setSeen([...seen, ...unseen]);
    setExpanded([...expanded, ...unseen]);
  }
  function expand(id: string | null) {
    if (id !== null && !expanded.includes(id)) {
      setExpanded((current) => [...current, id]);
    }
  }

  function focusMore(id: string | null) {
    const target =
      id === null
        ? newButton.current
        : document.querySelector<HTMLElement>(`[data-category-more="${id}"]`);
    target?.focus();
  }

  // Reads the tree again. The overlay is dropped once the answer is in, so the
  // screen never flashes back to the old tree between the two.
  async function reread() {
    const answer = await query.refetch();
    if (answer.isSuccess) {
      setOverlay(undefined);
    }
    return answer;
  }

  function tell(message: string, error: unknown, fields: string[]) {
    const failed = asRequestError(error);
    if (failed.statusCode === 401) {
      return; // ends the session (Refine's `onError`)
    }
    notification.error({
      key: noteKey,
      message,
      description: reasonOf(failed, fields),
    });
  }

  // ----- create -----

  async function submitCreate(
    parent: string | null,
    name: string,
  ): Promise<Outcome> {
    try {
      await createCategory({
        resource: "categories",
        values: parent === null ? { name } : { name, parent_id: parent },
        invalidates: [],
        successNotification: () => ({
          type: "success",
          message: "Category created.",
        }),
        errorNotification: false,
      });
    } catch (error) {
      const failed = asRequestError(error);
      if (failed.statusCode === 422) {
        const message = fieldMessage(failed, "name");
        if (message) {
          return { kind: "field", message };
        }
        // The parent: gone, or already as deep as a category may be.
        tell("Could not create category", failed, ["parent_id"]);
        void reread();
        return { kind: "done" };
      }
      tell("Could not create category", failed, []);
      return { kind: "failed" };
    }
    expand(parent);
    await reread();
    return { kind: "done" };
  }

  // ----- rename (optimistic) -----

  async function submitRename(id: string, name: string): Promise<Outcome> {
    const node = index.nodes.get(id);
    if (!node) {
      tell("Could not rename category", { statusCode: 404, message: "" }, []);
      return { kind: "done" };
    }
    if (name === node.name) {
      return { kind: "done" }; // nothing changed: no request, no new version
    }
    if (inFlight.current) {
      return { kind: "failed" }; // Save is loading: this cannot be pressed
    }
    begin();
    setOverlay(renamed(roots ?? [], id, name));
    try {
      await renameCategory({
        resource: "categories",
        id,
        values: { name, version: node.version },
        mutationMode: "optimistic",
        invalidates: [],
        successNotification: () => ({
          type: "success",
          message: "Category renamed.",
        }),
        errorNotification: false,
      });
    } catch (error) {
      setOverlay(undefined);
      void query.refetch();
      end();
      const failed = asRequestError(error);
      // These two are shown in the dialog, once: no notification as well.
      if (failed.statusCode === 409) {
        return { kind: "conflict" };
      }
      if (failed.statusCode === 422) {
        const message = fieldMessage(failed, "name");
        if (message) {
          return { kind: "field", message };
        }
      }
      // Anything else is said in a notification, and the dialog closes.
      tell("Could not rename category", failed, []);
      return { kind: "done" };
    }
    await reread();
    end();
    return { kind: "done" };
  }

  // `Reload` of the rename dialog: read the tree again and hand the current
  // name to the form.
  async function reloadName(id: string) {
    const answer = await query.refetch();
    if (!answer.isSuccess) {
      tell("Could not reload the tree", answer.error, []);
      return "failed" as const;
    }
    setOverlay(undefined);
    const fresh = indexTree(
      answer.data.data as unknown as CategoryNode[],
    ).nodes.get(id);
    return fresh ? { name: fresh.name } : ("gone" as const);
  }

  // ----- move (optimistic) -----

  async function requestMove(
    id: string,
    parent: string | null,
    position: number,
  ) {
    const node = index.nodes.get(id);
    if (!node || inFlight.current) {
      return;
    }
    // What the API would refuse is refused here, without a request. The tree
    // draws no drop line for such a target and `Move to…` greys it out, so
    // this is for what still gets through; "inside" cannot be asked for from
    // the screen at all.
    const why = refusal(index, id, parent);
    if (why === "depth") {
      notification.warning({ key: noteKey, message: depthMessage });
      return;
    }
    if (why) {
      return;
    }
    const rest = childrenOf(roots ?? [], index, parent).filter(
      (sibling) => sibling.id !== id,
    );
    const at = Math.min(Math.max(0, position), rest.length);
    const here = placeOf(index, id);
    if (here.parent === parent && here.position === at) {
      return; // dropped where it already is
    }
    begin();
    setOverlay(moved(roots ?? [], id, parent, at));
    expand(parent);
    try {
      await moveCategory({
        url: `${apiUrl}/categories/${id}/move`,
        method: "post",
        values: { parent_id: parent, position: at, version: node.version },
        successNotification: false,
        errorNotification: false,
      });
    } catch (error) {
      setOverlay(undefined);
      void query.refetch();
      end();
      tell("Could not move category", error, ["parent_id", "position"]);
      return;
    }
    await reread();
    end();
    focusMore(id);
  }

  function step(id: string, by: -1 | 1) {
    const node = index.nodes.get(id);
    const parent = index.parents.get(id) ?? null;
    if (node) {
      void requestMove(id, parent, node.position + by);
    }
  }

  const onDrop: NonNullable<TreeProps["onDrop"]> = (info: DropInfo) => {
    // rc-tree reports `dropPosition` as the node's index among its siblings
    // plus -1, 0 or 1 (above, onto, below).
    const at = String(info.node.pos).split("-");
    const relative = info.dropPosition - Number(at[at.length - 1]);
    const drop: Drop = {
      dragged: String(info.dragNode.key),
      target: String(info.node.key),
      onto: !info.dropToGap,
      after: relative > 0,
      open: info.node.expanded,
    };
    const where = dropTarget(roots ?? [], index, drop);
    if (where) {
      void requestMove(drop.dragged, where.parent, where.position);
    }
  };

  // No drop line where the move would be refused. rc-tree asks for each place
  // it could drop: 0 is inside `dropNode`, 1 and -1 are beside it, so the new
  // parent is `dropNode` or its parent.
  const allowDrop: NonNullable<TreeProps["allowDrop"]> = ({
    dragNode,
    dropNode,
    dropPosition,
  }) => {
    const target = String(dropNode.key);
    const parent =
      dropPosition === 0 ? target : (index.parents.get(target) ?? null);
    return refusal(index, String(dragNode.key), parent) === undefined;
  };

  // ----- delete (pessimistic, after asking) -----

  function askDelete(node: CategoryNode) {
    const parent = index.parents.get(node.id) ?? null;
    modal.confirm({
      title: `Delete “${node.name}”?`,
      content: "This cannot be undone.",
      okText: "Delete",
      okButtonProps: { danger: true },
      cancelText: "Cancel",
      autoFocusButton: "cancel",
      afterClose: () => focusMore(parent),
      onOk: () => removeCategory(node),
    });
  }

  async function removeCategory(node: CategoryNode) {
    try {
      await deleteCategory({
        resource: "categories",
        id: node.id,
        mutationMode: "pessimistic",
        invalidates: [],
        successNotification: false,
        errorNotification: false,
      });
    } catch (error) {
      const failed = asRequestError(error);
      if (failed.statusCode === 401) {
        return;
      }
      void reread();
      if (failed.statusCode === 404) {
        return; // already gone: the tree was out of date
      }
      if (failed.statusCode === 409) {
        notification.error({
          key: noteKey,
          message: "Cannot delete category",
          description: `“${node.name}” has subcategories or products.`,
        });
        return;
      }
      notification.error({
        key: noteKey,
        message: "Could not delete category",
        description: failureMessage(failed, "Try again."),
      });
      return;
    }
    await reread();
    notification.success({
      key: `category-deleted-${node.id}`,
      message: `Deleted “${node.name}”.`,
    });
  }

  // ----- the rows -----

  function menuFor(node: CategoryNode): MenuProps {
    const siblings = childrenOf(
      roots ?? [],
      index,
      index.parents.get(node.id) ?? null,
    );
    const atDepthLimit = depthOf(index, node.id) >= maxDepth;
    const inUse = node.children.length > 0 || node.product_count > 0;
    // A disabled item says why in the item itself, on a second line (a touch
    // user cannot hover), and that line is part of the item's name. While a
    // change is in flight the items are disabled for that reason alone, and
    // say nothing.
    const item = (label: string, why?: string): ReactNode =>
      why && !busy ? (
        <span className="backroom-menu-item">
          <span>{label}</span>{" "}
          <Typography.Text type="secondary" className="backroom-menu-reason">
            {why}
          </Typography.Text>
        </span>
      ) : (
        label
      );
    const first = node.position <= 0;
    const last = node.position >= siblings.length - 1;
    return {
      items: [
        ...(canCreate
          ? [
              {
                key: "add",
                label: item(
                  "Add subcategory",
                  atDepthLimit ? depthMessage : undefined,
                ),
                disabled: atDepthLimit,
              },
            ]
          : []),
        ...(canEdit
          ? [
              { key: "rename", label: "Rename", disabled: busy },
              {
                key: "up",
                label: item("Move up", first ? firstText : undefined),
                disabled: first || busy,
              },
              {
                key: "down",
                label: item("Move down", last ? lastText : undefined),
                disabled: last || busy,
              },
              { key: "move", label: "Move to…", disabled: busy },
            ]
          : []),
        ...(canDelete
          ? [
              {
                key: "delete",
                label: item("Delete", inUse ? deleteBlocked : undefined),
                danger: true,
                disabled: inUse || busy,
              },
            ]
          : []),
      ],
      onClick: ({ key, domEvent }) => {
        domEvent.stopPropagation();
        switch (key) {
          case "add":
            setDialog({ kind: "create", parent: node.id });
            break;
          case "rename":
            setDialog({ kind: "rename", id: node.id });
            break;
          case "up":
            step(node.id, -1);
            break;
          case "down":
            step(node.id, 1);
            break;
          case "move":
            setDialog({ kind: "move", id: node.id });
            break;
          case "delete":
            askDelete(node);
            break;
        }
      },
    };
  }

  function row(data: { key: unknown }) {
    const node = index.nodes.get(String(data.key));
    if (!node) {
      return null;
    }
    // The whole branch, so a parent shows the total a shop owner expects.
    const count = productsText(branchProducts(node));
    return (
      <span className="backroom-category-row">
        <span className="backroom-category-name">{node.name}</span>
        {count ? (
          <Typography.Text type="secondary" className="backroom-category-count">
            {count}
          </Typography.Text>
        ) : null}
        {canCreate || canEdit || canDelete ? (
          <Dropdown
            trigger={["click"]}
            placement="bottomRight"
            menu={menuFor(node)}
            // From the keyboard the first enabled item takes focus; Escape
            // closes the menu and gives focus back (rc-dropdown listens on
            // `window`, so the button must not stop its key events).
            autoFocus
          >
            <Button
              type="text"
              className={phone ? "backroom-touch" : ""}
              aria-label={`Actions for ${node.name}`}
              aria-haspopup="menu"
              data-category-more={node.id}
              icon={<Icon path={morePath} />}
            />
          </Dropdown>
        ) : null}
      </span>
    );
  }

  // ----- the screen -----

  const showFailure = failure && failure.statusCode !== 401;
  const empty = query.isSuccess && roots?.length === 0 && !overlay;
  const dialogNode =
    dialog && dialog.kind !== "create" ? index.nodes.get(dialog.id) : undefined;

  return (
    <div>
      <div
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 12,
          // The space under the heading does not depend on what follows it
          // (the drag hint is only there for some users and widths).
          marginBottom: 16,
        }}
      >
        <Typography.Title level={2} style={{ margin: 0 }}>
          Categories
        </Typography.Title>
        {empty || !canCreate ? null : (
          <Button
            ref={newButton}
            type="primary"
            icon={<Icon path={plusPath} />}
            onClick={() => setDialog({ kind: "create", parent: null })}
          >
            New category
          </Button>
        )}
      </div>
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load categories."
          }
          action={
            <Button size="small" onClick={() => void reread()}>
              Retry
            </Button>
          }
          style={{ margin: "16px 0" }}
        />
      ) : null}
      {empty ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="No categories yet."
        >
          {canCreate ? (
            <Button
              type="primary"
              onClick={() => setDialog({ kind: "create", parent: null })}
            >
              New category
            </Button>
          ) : null}
        </Empty>
      ) : roots === undefined ? (
        showFailure ? null : (
          <Spin style={{ display: "block", margin: "48px auto" }} />
        )
      ) : (
        <>
          {phone || !canEdit ? null : (
            <Typography.Paragraph
              type="secondary"
              style={{ margin: "0 0 8px" }}
            >
              {dragHint}
            </Typography.Paragraph>
          )}
          <Tree
            className="backroom-category-tree"
            aria-label="Categories"
            blockNode
            selectable={false}
            treeData={treeData}
            expandedKeys={expanded}
            autoExpandParent={false}
            onExpand={(keys) => setExpanded(keys.map(String))}
            titleRender={row}
            draggable={
              phone || busy || !canEdit
                ? false
                : { icon: <Icon path={dragHandlePath} /> }
            }
            allowDrop={allowDrop}
            onDrop={onDrop}
          />
        </>
      )}

      {dialog?.kind === "create" ? (
        <NameModal
          key="create"
          title={
            dialog.parent === null
              ? "New category"
              : `New subcategory of ${index.nodes.get(dialog.parent)?.name ?? ""}`
          }
          initialName=""
          onSubmit={(name) => submitCreate(dialog.parent, name)}
          onClosed={() => {
            focusMore(dialog.parent);
            setDialog(undefined);
          }}
        />
      ) : null}
      {dialog?.kind === "rename" && dialogNode ? (
        <NameModal
          key={`rename-${dialog.id}`}
          title="Rename category"
          initialName={dialogNode.name}
          pending={busy}
          onSubmit={(name) => submitRename(dialog.id, name)}
          onReload={() => reloadName(dialog.id)}
          onClosed={() => {
            focusMore(dialog.id);
            setDialog(undefined);
          }}
        />
      ) : null}
      {dialog?.kind === "move" && dialogNode && roots ? (
        <MoveModal
          key={`move-${dialog.id}`}
          roots={roots}
          node={dialogNode}
          parent={index.parents.get(dialog.id) ?? null}
          pending={busy}
          onSubmit={(parent) =>
            // The last place among its new siblings.
            requestMove(dialog.id, parent, Number.POSITIVE_INFINITY)
          }
          onClosed={() => {
            focusMore(dialog.id);
            setDialog(undefined);
          }}
        />
      ) : null}
    </div>
  );
}
