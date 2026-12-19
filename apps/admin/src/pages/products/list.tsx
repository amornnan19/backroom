import { getDefaultSortOrder, useTable } from "@refinedev/antd";
import {
  useDelete,
  useDeleteMany,
  useInvalidate,
  useUpdateMany,
  type CrudFilter,
  type CrudSort,
} from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Checkbox,
  Drawer,
  Empty,
  Grid,
  Input,
  Pagination,
  Popover,
  Select,
  Space,
  Spin,
  Table,
  Tag,
  Typography,
  type TableProps,
} from "antd";
import dayjs from "dayjs";
import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from "react";
import { Link, useNavigate } from "react-router";
import type { ProductListItem } from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useAccess } from "../../access";
import { useBranchPath } from "../../branch";
import {
  deletePath,
  editPath,
  filterPath,
  Icon,
  plusPath,
  productIcon,
  searchPath,
} from "../../icons";
import { formatBaht } from "../../money";
import {
  BulkBar,
  count as productCount,
  failureOf,
  FailureAlert,
  type BulkAction,
  type Chosen,
  type Failure,
} from "./bulk";
import { useCategoryChoices } from "./categories";
import { FilterPanel } from "./filter-panel";
import {
  activeCount,
  noFilters,
  priceText,
  readFilters,
  statusText,
  writeFilters,
  type ListFilters,
} from "./filters";
import { statuses } from "./model";
import { PriceModal, type PriceChange } from "./price-modal";
import { mergeSorters, sortSummary, type TableSorter } from "./sorters";

// The product's image at 40 by 40 px, or a neutral block when it has none. It
// is decoration beside the name, so it has no text of its own.
function Thumbnail({ image }: { image: ProductListItem["image"] }) {
  // The file can be gone while the row says there is an image: that shows as
  // no image, not as a broken one.
  const [failedUrl, setFailedUrl] = useState<string>();
  return image && failedUrl !== image.url ? (
    <img
      className="backroom-thumb"
      src={image.url}
      alt=""
      loading="lazy"
      onError={() => setFailedUrl(image.url)}
    />
  ) : (
    <span className="backroom-thumb backroom-thumb-empty" aria-hidden="true">
      {productIcon}
    </span>
  );
}

const searchDelayMs = 300;
const undoWindowMs = 5000;
// Undo is taken away this long before the window ends, so that a click can
// never meet a request that has already left: Refine sends it only after the
// full window (its countdown ticks once a second and never early).
const sendingLeadMs = 500;
const pageSizes = [10, 20, 50, 100];
const dash = "–";
const maxSortKeys = 3;
const defaultSort: CrudSort[] = [{ field: "name", order: "asc" }];

function formatUpdated(iso: string): string {
  return dayjs(iso).format("D MMM YYYY, HH:mm");
}

function total(n: number): string {
  return n === 1 ? "1 product" : `${n} products`;
}

function variantsText(n: number): string {
  return n === 1 ? "1 variant" : `${n} variants`;
}

const sortOptions = [
  { value: "name:asc", label: "Name (A–Z)" },
  { value: "name:desc", label: "Name (Z–A)" },
  { value: "price:asc", label: "Price (low to high)" },
  { value: "price:desc", label: "Price (high to low)" },
  { value: "updated_at:desc", label: "Recently updated" },
];

// A row whose deletion has been asked for. Refine's undoable mode takes the
// row out of its cache at once, so the page keeps its own copy to show it
// where it was, dimmed, until the request has settled. While `phase` is
// "undo" the Undo button works; later the request is on its way and nothing
// can stop it.
type Pending = {
  product: ProductListItem;
  index: number; // where the row was on screen
  view: string; // the page, sort and filters it was on
  phase: "undo" | "sending";
};

// The pending rows back in the places they were taken from, if the view is
// the one they were taken from.
function withPending(
  rows: ProductListItem[],
  pending: Record<string, Pending>,
  view: string,
): ProductListItem[] {
  const merged = [...rows];
  const missing = Object.values(pending)
    .filter(
      (item) =>
        item.view === view && !merged.some((row) => row.id === item.product.id),
    )
    .sort((a, b) => a.index - b.index);
  for (const item of missing) {
    merged.splice(Math.min(item.index, merged.length), 0, item.product);
  }
  return merged;
}

function StatusTag({ status }: { status: ProductListItem["status"] }) {
  const label = statuses.find((item) => item.value === status)?.label ?? status;
  if (status === "active") {
    return <Tag color="green">{label}</Tag>;
  }
  if (status === "archived") {
    return (
      <Tag bordered={false} className="backroom-tag-grey">
        {label}
      </Tag>
    );
  }
  return <Tag>{label}</Tag>;
}

// A link that looks like a button. A plain click goes through the router;
// a click with a modifier key, or a middle click, is left to the browser.
function LinkButton({
  to,
  children,
  ...rest
}: {
  to: string;
  children?: ReactNode;
  className?: string;
  "aria-label"?: string;
  title?: string;
  icon?: ReactNode;
  type?: "text";
}) {
  const navigate = useNavigate();
  function go(event: MouseEvent<HTMLElement>) {
    if (
      event.button !== 0 ||
      event.metaKey ||
      event.ctrlKey ||
      event.shiftKey ||
      event.altKey
    ) {
      return;
    }
    event.preventDefault();
    navigate(to);
  }
  return (
    <Button href={to} onClick={go} {...rest}>
      {children}
    </Button>
  );
}

export function ProductListPage() {
  const { notification } = AntdApp.useApp();
  const { mutateAsync: deleteOne } = useDelete<ProductListItem, RequestError>();
  const { mutateAsync: deleteMany } = useDeleteMany<
    ProductListItem,
    RequestError
  >();
  const { mutateAsync: updateMany } = useUpdateMany<
    ProductListItem,
    RequestError
  >();
  const { modal } = AntdApp.useApp();
  const invalidate = useInvalidate();
  const navigate = useNavigate();
  const branchPath = useBranchPath();
  // What the user may do to a product: a control they may not use is absent.
  const { can } = useAccess();
  const canCreate = can("products", "create");
  const canEdit = can("products", "edit");
  const canDelete = can("products", "delete");
  // The selection is for the bulk actions: without any, there is none.
  const canSelect = canEdit || canDelete;
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;
  const choices = useCategoryChoices();

  const {
    tableProps,
    tableQuery,
    filters,
    setFilters,
    sorters,
    setSorters,
    currentPage,
    setCurrentPage,
    pageSize,
    setPageSize,
  } = useTable<ProductListItem, RequestError>({
    resource: "products",
    syncWithLocation: true,
    pagination: { pageSize: 20 },
    sorters: { initial: defaultSort },
    // The filters the user sets replace the previous ones.
    filters: { defaultBehavior: "replace" },
    // The page shows a failure inline, with Retry.
    errorNotification: false,
    queryOptions: { retry: false },
  });

  const applied = readFilters(filters);
  const activeFilters = activeCount(applied);
  const anyFilter = activeFilters > 0 || applied.search.trim() !== "";

  function apply(next: ListFilters) {
    setFilters(writeFilters(next), "replace");
    setCurrentPage(1);
  }

  // The search box. Typing is applied once the user has stopped for a moment
  // (Enter applies at once); what is in the URL fills the box when the page
  // opens, and again whenever it changes while the user is not typing.
  const [text, setText] = useState(applied.search);
  const [typing, setTyping] = useState(false);
  const [seen, setSeen] = useState(applied.search);
  if (applied.search !== seen) {
    setSeen(applied.search);
    if (!typing) {
      setText(applied.search);
    }
  }
  const searchTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(searchTimer.current), []);

  function submitSearch(value: string) {
    clearTimeout(searchTimer.current);
    setTyping(false);
    // Against the filters as they are when the timer runs, not when it began.
    setFilters((current: CrudFilter[]) =>
      writeFilters({ ...readFilters(current), search: value }),
    );
    setCurrentPage(1);
  }

  function typeSearch(value: string) {
    setText(value);
    setTyping(true);
    clearTimeout(searchTimer.current);
    searchTimer.current = setTimeout(() => submitSearch(value), searchDelayMs);
  }

  function clearEverything() {
    clearTimeout(searchTimer.current);
    setTyping(false);
    setText("");
    apply(noFilters);
  }

  // The panel: a popover on a desktop, a drawer from the bottom on a phone.
  const [panelOpen, setPanelOpen] = useState(false);
  const panel = (
    <FilterPanel
      applied={applied}
      choices={choices}
      onApply={(next) => {
        apply(next);
        setPanelOpen(false);
        filtersRef.current?.focus();
      }}
      onClearAll={() => {
        apply({ ...noFilters, search: applied.search });
        setPanelOpen(false);
        filtersRef.current?.focus();
      }}
    />
  );
  // The popover's keyboard: Escape, and Tab out of either end of the panel,
  // close it and put focus back on the button (the popover is rendered at the
  // end of the page, so Tab would otherwise fall out of it onto `<body>`).
  const filtersRef = useRef<HTMLButtonElement>(null);
  function closePanelToButton() {
    setPanelOpen(false);
    filtersRef.current?.focus();
  }
  function onPanelKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape" && !event.defaultPrevented) {
      event.preventDefault();
      closePanelToButton();
      return;
    }
    if (event.key !== "Tab") {
      return;
    }
    const controls = [
      ...event.currentTarget.querySelectorAll<HTMLElement>(
        "input, button, select, textarea, [tabindex]",
      ),
    ].filter(
      (el) =>
        !el.hasAttribute("disabled") &&
        el.getAttribute("tabindex") !== "-1" &&
        el.getAttribute("aria-hidden") !== "true",
    );
    const edge = event.shiftKey ? controls[0] : controls[controls.length - 1];
    if (edge !== undefined && event.target === edge) {
      event.preventDefault();
      closePanelToButton();
    }
  }
  const filtersButton = (
    <Button
      ref={filtersRef}
      className={phone ? "backroom-touch" : ""}
      icon={<Icon path={filterPath} outline />}
      aria-haspopup="dialog"
      aria-expanded={panelOpen}
      onClick={phone ? () => setPanelOpen(true) : undefined}
    >
      {activeFilters > 0 ? `Filters (${activeFilters})` : "Filters"}
    </Button>
  );

  // The tags of the filters that are on.
  const tags: { key: string; text: string; remove: () => void }[] = [];
  if (applied.status.length > 0) {
    tags.push({
      key: "status",
      text: `Status: ${statusText(applied)}`,
      remove: () => apply({ ...applied, status: [] }),
    });
  }
  if (applied.category !== undefined) {
    tags.push({
      key: "category",
      text: `Category: ${choices.nameOf(applied.category) ?? dash}`,
      remove: () => apply({ ...applied, category: undefined }),
    });
  }
  if (applied.priceFrom !== undefined || applied.priceTo !== undefined) {
    tags.push({
      key: "price",
      text: `Price: ${priceText(applied)}`,
      remove: () =>
        apply({ ...applied, priceFrom: undefined, priceTo: undefined }),
    });
  }

  const refresh = () =>
    void invalidate({ resource: "products", invalidates: ["list", "many"] });

  // What the table shows. A load that failed leaves the last rows that did
  // load on screen (TanStack drops the data of a query key that fails).
  const answer = tableQuery.data;
  const [kept, setKept] = useState<typeof answer>();
  if (answer && kept !== answer) {
    setKept(answer);
  }
  const failure = tableQuery.error;
  const loaded = answer ?? (failure ? kept : undefined);
  const loadedRows = loaded?.data ?? [];

  // Deleting: see `Pending`.
  const view = JSON.stringify([currentPage, pageSize, sorters, filters]);
  const [pending, setPending] = useState<Record<string, Pending>>({});
  const cancels = useRef<Record<string, () => void>>({});
  const timers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});
  // Deletions that were pending together: Refine puts back, on undo or on a
  // failure, the rows it saw when it started, which can be stale for them.
  const overlapped = useRef(new Set<string>());
  useEffect(() => {
    const running = timers.current;
    return () => Object.values(running).forEach(clearTimeout);
  }, []);

  const rows = withPending(loadedRows, pending, view);
  const restored = rows.length - loadedRows.length;
  const count = (loaded?.total ?? 0) + restored;

  // Bulk actions: the products chosen (kept across pages and sorts; cleared
  // when the search or the filters change), and what the bulk request that is
  // on its way is doing.
  const [chosen, setChosen] = useState<Record<string, Chosen>>({});
  const chosenList = Object.values(chosen);
  const filterKey = JSON.stringify(filters);
  const [chosenFor, setChosenFor] = useState(filterKey);
  if (filterKey !== chosenFor) {
    setChosenFor(filterKey);
    setChosen({});
  }
  // The user lost every bulk action: nothing stays selected behind the bar
  // that is gone.
  if (!canSelect && chosenList.length > 0) {
    setChosen({});
  }
  const [busy, setBusy] = useState<BulkAction>();
  const [priceOpen, setPriceOpen] = useState(false);
  const [priceFailure, setPriceFailure] = useState<Failure>();
  const [bulkFailure, setBulkFailure] = useState<Failure>();
  // A bulk delete in its undo window or on its way: the ids it was asked for.
  // `total` is the number of products the list had when it started: Refine's
  // optimistic update takes one off the total, not one for each id, so the
  // pager shows this until the delete has finished or been undone.
  const [bulk, setBulk] = useState<{
    ids: string[];
    phase: "undo" | "sending";
    total: number;
  }>();
  const bulkCancel = useRef<(() => void) | undefined>(undefined);
  const bulkTimer = useRef<ReturnType<typeof setTimeout> | undefined>(
    undefined,
  );
  useEffect(() => () => clearTimeout(bulkTimer.current), []);
  const bulkIds = new Set(bulk?.ids);
  const shownTotal = bulk?.total ?? count;
  const isDeleting = (id: string) =>
    pending[id] !== undefined || bulkIds.has(id);
  // A single-row delete is pending (a bulk delete puts its rows in `pending`
  // too, so it is told apart by `bulk`).
  const rowDeleting = bulk === undefined && Object.keys(pending).length > 0;
  const locked = (id: string) => busy !== undefined || isDeleting(id);
  // A row's own Delete waits while a bulk request or a bulk delete is on.
  const deletePaused = busy !== undefined || bulk !== undefined;

  // Focus goes to the first checkbox of the list after the control that had it
  // has gone (Clear selection, the bar after an action, Undo): never <body>.
  // The effect below runs after the render that removed the control. While a
  // bulk delete is on its way every checkbox is disabled, and a disabled one
  // cannot take focus: the list itself takes it then.
  const [listBox, setListBox] = useState<HTMLDivElement | null>(null);
  const focusPending = useRef(false);
  useEffect(() => {
    if (!focusPending.current || listBox === null) {
      return;
    }
    const target = listBox.querySelector<HTMLInputElement>(
      ".ant-table-thead input[type=checkbox], .backroom-cards input[type=checkbox]:not(:disabled)",
    );
    if (target || bulk !== undefined) {
      focusPending.current = false;
      (target && !target.disabled ? target : listBox).focus();
    }
  });
  function focusSelect() {
    focusPending.current = true;
  }
  function pick(keys: React.Key[], picked: ProductListItem[]) {
    setChosen((previous) => {
      const next: Record<string, Chosen> = {};
      for (const key of keys) {
        const id = String(key);
        const row =
          picked.find((item) => item?.id === id) ??
          rows.find((item) => item.id === id);
        const item = row
          ? { id, name: row.name, status: row.status }
          : previous[id];
        if (item) {
          next[id] = item;
        }
      }
      return next;
    });
  }

  function toggle(product: ProductListItem, on: boolean) {
    setChosen((previous) => {
      const next = { ...previous };
      if (on) {
        next[product.id] = {
          id: product.id,
          name: product.name,
          status: product.status,
        };
      } else {
        delete next[product.id];
      }
      return next;
    });
  }

  function clearSelection() {
    setChosen({});
    setBulkFailure(undefined);
    focusSelect();
  }

  function settle(id: string) {
    clearTimeout(timers.current[id]);
    delete timers.current[id];
    delete cancels.current[id];
    setPending((current) => {
      const rest = { ...current };
      delete rest[id];
      return rest;
    });
    if (overlapped.current.delete(id)) {
      refresh();
    }
  }

  function undo(id: string) {
    cancels.current[id]?.();
  }

  function remove(product: ProductListItem) {
    const id = product.id;
    if (bulk !== undefined) {
      return;
    }
    if (Object.keys(pending).length > 0) {
      overlapped.current.add(id);
      Object.keys(pending).forEach((other) => overlapped.current.add(other));
    }
    setPending((current) => ({
      ...current,
      [id]: {
        product,
        index: rows.findIndex((row) => row.id === id),
        view,
        phase: "undo",
      },
    }));
    deleteOne({
      resource: "products",
      id,
      mutationMode: "undoable",
      undoableTimeout: undoWindowMs,
      // Not refetched after every outcome (see below): a 401 would refetch the
      // list into a second sign-out.
      invalidates: [],
      // Giving `onCancel` makes Refine's own countdown silent: the Undo is
      // the row's. This runs when Refine starts the window.
      onCancel: (cancelMutation) => {
        cancels.current[id] = cancelMutation;
        timers.current[id] = setTimeout(() => {
          delete cancels.current[id];
          setPending((current) =>
            current[id]
              ? { ...current, [id]: { ...current[id], phase: "sending" } }
              : current,
          );
        }, undoWindowMs - sendingLeadMs);
      },
      successNotification: false,
      errorNotification: false,
    })
      .then(() => {
        settle(id);
        setChosen((previous) => {
          const rest = { ...previous };
          delete rest[id];
          return rest;
        });
        refresh();
        notification.success({
          key: `product-deleted-${id}`,
          message: `Deleted “${product.name}”.`,
        });
      })
      .catch((error: unknown) => {
        settle(id);
        if (!isRequestError(error)) {
          return; // Undo: the row is back, nothing was sent
        }
        if (error.statusCode === 401) {
          return; // ends the session (Refine's `onError`)
        }
        if (error.statusCode === 404) {
          refresh(); // already gone: the list was out of date
          return;
        }
        if (error.statusCode === 409) {
          const inUse = error.message === "record is in use";
          notification.error({
            key: `product-delete-error-${id}`,
            message: "Cannot delete product",
            description: inUse
              ? `“${product.name}” has stock or order history.`
              : "Only draft products can be deleted.",
          });
          // The row was not deleted, and Refine put back what it had seen.
          refresh();
          return;
        }
        notification.error({
          key: `product-delete-error-${id}`,
          message: "Could not delete product",
          description: failureMessage(error, "Try again."),
        });
      });
  }

  // Change price and Archive: one `updateMany`, pessimistic. Done: the
  // selection goes, the list reloads. Refused: `onFail` shows why.
  async function changeMany(
    action: "price" | "archive",
    values: PriceChange | { status: "archived" },
    sent: Chosen[],
    done: string,
    title: string,
    onFail: (failure: Failure) => void,
  ) {
    setBulkFailure(undefined);
    setBusy(action);
    try {
      await updateMany({
        resource: "products",
        ids: sent.map((item) => item.id),
        values,
        mutationMode: "pessimistic",
        // Not refetched after every outcome: a 401 would refetch the list into
        // a second sign-out.
        invalidates: [],
        successNotification: false,
        errorNotification: false,
      });
      setChosen({});
      setPriceOpen(false);
      focusSelect();
      refresh();
      notification.success({ key: `product-bulk-${action}`, message: done });
    } catch (error) {
      if (!isRequestError(error) || error.statusCode === 401) {
        return; // a 401 ends the session (Refine's `onError`)
      }
      onFail(failureOf(error, sent, title));
    } finally {
      setBusy(undefined);
    }
  }

  function changePrice(change: PriceChange) {
    setPriceFailure(undefined);
    void changeMany(
      "price",
      change,
      chosenList,
      `Changed the price of ${productCount(chosenList.length)}.`,
      "Nothing was changed.",
      setPriceFailure,
    );
  }

  function archive() {
    const sent = chosenList;
    modal.confirm({
      title: `Archive ${productCount(sent.length)}?`,
      content: "They stay in the list with the status Archived.",
      okText: "Archive",
      cancelText: "Cancel",
      autoFocusButton: "cancel",
      onOk: () => {
        void changeMany(
          "archive",
          { status: "archived" },
          sent,
          `Archived ${productCount(sent.length)}.`,
          "Nothing was archived.",
          setBulkFailure,
        );
      },
    });
  }

  function endBulk(ids: string[]) {
    clearTimeout(bulkTimer.current);
    bulkCancel.current = undefined;
    setBulk(undefined);
    setBusy(undefined);
    setPending((current) => {
      const rest = { ...current };
      ids.forEach((id) => delete rest[id]);
      return rest;
    });
  }

  // Delete follows the single-row pattern: the products stay where they are,
  // dimmed, and one Undo takes the whole delete back until the request is
  // about to leave.
  function bulkRemove() {
    const sent = chosenList;
    const ids = sent.map((item) => item.id);
    setBulkFailure(undefined);
    setBusy("delete");
    setBulk({ ids, phase: "undo", total: count });
    setPending((current) => {
      const next = { ...current };
      rows.forEach((row, index) => {
        if (ids.includes(row.id)) {
          next[row.id] = { product: row, index, view, phase: "undo" };
        }
      });
      return next;
    });
    deleteMany({
      resource: "products",
      ids,
      mutationMode: "undoable",
      undoableTimeout: undoWindowMs,
      invalidates: [],
      // Giving `onCancel` makes Refine's own countdown silent: the Undo is the
      // bar's. This runs when Refine starts the window.
      onCancel: (cancelMutation) => {
        bulkCancel.current = cancelMutation;
        bulkTimer.current = setTimeout(() => {
          bulkCancel.current = undefined;
          focusSelect();
          setBulk((current) =>
            current ? { ...current, phase: "sending" } : current,
          );
        }, undoWindowMs - sendingLeadMs);
      },
      successNotification: false,
      errorNotification: false,
    })
      .then(() => {
        endBulk(ids);
        setChosen({});
        focusSelect();
        refresh();
        notification.success({
          key: "product-bulk-delete",
          message: `Deleted ${productCount(ids.length)}.`,
        });
      })
      .catch((error: unknown) => {
        endBulk(ids);
        if (!isRequestError(error)) {
          return; // Undo: the rows are back, nothing was sent
        }
        if (error.statusCode === 401) {
          return; // ends the session (Refine's `onError`)
        }
        // The rows were not deleted, and Refine put back what it had seen.
        refresh();
        setBulkFailure(failureOf(error, sent, "Nothing was deleted."));
      });
  }

  // A page past the end (the last row of the last page was deleted, or an old
  // link): go to the last page that has rows.
  const lastPage = Math.max(1, Math.ceil((loaded?.total ?? 0) / pageSize));
  useEffect(() => {
    if (
      tableQuery.isSuccess &&
      !tableQuery.isPlaceholderData &&
      (loaded?.total ?? 0) > 0 &&
      rows.length === 0 &&
      currentPage > lastPage
    ) {
      setCurrentPage(lastPage);
    }
  });

  const emptyDatabase =
    tableQuery.isSuccess &&
    !tableQuery.isPlaceholderData &&
    loaded?.total === 0 &&
    rows.length === 0 &&
    !anyFilter;

  const emptyText = !tableQuery.isFetched ? null : anyFilter ? (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No products match your search and filters."
    >
      <Button type="link" onClick={clearEverything}>
        Clear search and filters
      </Button>
    </Empty>
  ) : (
    <Empty
      image={Empty.PRESENTED_IMAGE_SIMPLE}
      description="No products yet."
    />
  );

  // Ant Design sorts a focused header on Enter only, and swallows other keys
  // before a column's own handler sees them. A header is a button to a
  // keyboard, so Space is handled here, on the way up.
  function spaceSorts(event: KeyboardEvent<HTMLElement>) {
    const header = (event.target as HTMLElement).closest?.(
      "th.ant-table-column-has-sorters",
    );
    if (event.key === " " && header instanceof HTMLElement) {
      event.preventDefault();
      header.click();
    }
  }

  // A sort header was clicked, or the page changed. Ant Design hands back the
  // sorted columns in column order, the one just clicked last; the order the
  // user built them in is kept here (`mergeSorters`).
  const onTableChange: NonNullable<TableProps<ProductListItem>["onChange"]> = (
    pagination,
    _filters,
    sorter,
  ) => {
    const next = mergeSorters(
      sorters,
      sorter as TableSorter | TableSorter[],
      defaultSort,
    );
    if (JSON.stringify(next) !== JSON.stringify(sorters)) {
      if (next.length > maxSortKeys) {
        notification.warning({
          key: "product-sort-limit",
          message: "Sort by at most 3 columns",
          description: "Remove the sort of one column before adding another.",
        });
        return;
      }
      setSorters(next as CrudSort[]);
      setCurrentPage(1);
      return;
    }
    setCurrentPage(pagination.current ?? 1);
    setPageSize(pagination.pageSize ?? pageSize);
  };

  // What takes the place of the buttons of a row that is being deleted.
  function undoOrWait(product: ProductListItem) {
    return pending[product.id]?.phase === "undo" && !bulkIds.has(product.id) ? (
      <Button
        // The same height as the buttons it replaces, so the row keeps its height.
        size="middle"
        // Delete left the page when it was pressed: put focus on what replaced it.
        autoFocus
        className={phone ? "backroom-touch" : ""}
        aria-label={`Undo deleting ${product.name}`}
        onClick={() => undo(product.id)}
      >
        Undo
      </Button>
    ) : (
      <span role="status" aria-label={`Deleting ${product.name}`}>
        <Spin size="small" />
      </span>
    );
  }

  const editTo = (product: ProductListItem) =>
    branchPath(`/products/${product.id}/edit`);

  // The name leads to the edit page only for a user who may edit.
  function nameLink(product: ProductListItem) {
    return canEdit ? (
      <Link to={editTo(product)}>{product.name}</Link>
    ) : (
      product.name
    );
  }

  function nameCell(product: ProductListItem) {
    return (
      <span className="backroom-name-cell">
        <Thumbnail image={product.image} />
        <span>
          {isDeleting(product.id) ? (
            // On one line, so the row keeps its height and the rows below
            // stay put.
            <>
              {product.name}
              <Typography.Text type="secondary" className="backroom-deleting">
                Deleting…
              </Typography.Text>
            </>
          ) : (
            nameLink(product)
          )}
        </span>
      </span>
    );
  }

  const showFailure = failure && failure.statusCode !== 401;
  const showList = !(showFailure && rows.length === 0);

  const selectedCount = bulk ? bulk.ids.length : chosenList.length;
  // At 576 px and wider the box is always there; on a phone it is only there
  // while something is selected.
  const bar =
    canSelect && (selectedCount > 0 || !phone) ? (
      <BulkBar
        selected={selectedCount}
        phone={phone}
        hasNonDraft={chosenList.some((item) => item.status !== "draft")}
        rowDeleting={rowDeleting}
        selectedDeleting={
          rowDeleting &&
          chosenList.some((item) => pending[item.id] !== undefined)
        }
        busy={busy}
        deleting={bulk?.phase}
        canEdit={canEdit}
        canDelete={canDelete}
        onPrice={() => {
          setPriceFailure(undefined);
          setPriceOpen(true);
        }}
        onArchive={archive}
        onDelete={bulkRemove}
        onUndo={() => bulkCancel.current?.()}
        onClear={clearSelection}
      />
    ) : null;

  const sortColumn = (field: string) => ({
    sorter: { multiple: 1 },
    sortDirections: ["ascend" as const, "descend" as const],
    sortOrder: getDefaultSortOrder(field, sorters) ?? null,
  });

  return (
    <div ref={setListBox} tabIndex={-1} style={{ outline: "none" }}>
      <div
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 12,
        }}
      >
        <Typography.Title level={2} style={{ margin: 0 }}>
          Products
        </Typography.Title>
        {emptyDatabase || !canCreate ? null : (
          <Button
            type="primary"
            className={phone ? "backroom-touch" : ""}
            icon={<Icon path={plusPath} />}
            onClick={() => navigate(branchPath("/products/new"))}
          >
            New product
          </Button>
        )}
      </div>
      {emptyDatabase ? null : (
        <>
          <div
            style={{
              display: "flex",
              flexWrap: "wrap",
              gap: 8,
              margin: "16px 0 8px",
            }}
          >
            <Input
              allowClear
              placeholder="Search by name or SKU"
              aria-label="Search by name or SKU"
              prefix={<Icon path={searchPath} />}
              style={{ maxWidth: 360, flex: "1 1 220px" }}
              value={text}
              onChange={(event) => typeSearch(event.target.value)}
              onPressEnter={() => submitSearch(text)}
            />
            {phone ? (
              filtersButton
            ) : (
              <Popover
                trigger="click"
                placement="bottomLeft"
                open={panelOpen}
                onOpenChange={setPanelOpen}
                destroyOnHidden
                afterOpenChange={(open) => {
                  if (open) {
                    document.getElementById("filter-status")?.focus();
                  }
                }}
                content={
                  <div style={{ width: 320 }} onKeyDown={onPanelKeyDown}>
                    {panel}
                  </div>
                }
              >
                {filtersButton}
              </Popover>
            )}
          </div>
          {tags.length > 0 ? (
            <Space size={[8, 8]} wrap style={{ marginBottom: 8 }}>
              {tags.map((tag) => (
                <Tag
                  key={tag.key}
                  closable
                  onClose={tag.remove}
                  closeIcon={
                    <button
                      type="button"
                      className="backroom-tag-close"
                      aria-label={`Remove filter ${tag.text}`}
                    >
                      ×
                    </button>
                  }
                >
                  {tag.text}
                </Tag>
              ))}
            </Space>
          ) : null}
        </>
      )}
      {phone ? (
        <Drawer
          title="Filters"
          placement="bottom"
          height="auto"
          open={panelOpen}
          onClose={() => setPanelOpen(false)}
          destroyOnHidden
        >
          {panel}
        </Drawer>
      ) : null}
      {phone && !emptyDatabase ? (
        <div className="backroom-sort">
          <label htmlFor="product-sort">Sort by</label>
          <Select
            id="product-sort"
            options={sortOptions}
            value={
              sorters.length === 1 && sorters[0]
                ? `${sorters[0].field}:${sorters[0].order}`
                : null
            }
            placeholder={sorters.length > 1 ? "Several columns" : undefined}
            onChange={(value: string) => {
              const [field = "name", order = "asc"] = value.split(":");
              setSorters([{ field, order: order === "desc" ? "desc" : "asc" }]);
              setCurrentPage(1);
            }}
            style={{ flex: 1 }}
          />
        </div>
      ) : null}
      {phone || emptyDatabase ? null : bar}
      {bulkFailure ? (
        <FailureAlert
          failure={bulkFailure}
          onClose={() => setBulkFailure(undefined)}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {showFailure ? (
        <Alert
          type="error"
          showIcon
          message={
            isRequestError(failure) && isUnreachable(failure)
              ? unreachableText
              : "Could not load products."
          }
          action={
            <Button size="small" onClick={() => void tableQuery.refetch()}>
              Retry
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {emptyDatabase ? (
        <Empty
          image={Empty.PRESENTED_IMAGE_SIMPLE}
          description="No products yet."
        >
          {canCreate ? (
            <Button
              type="primary"
              onClick={() => navigate(branchPath("/products/new"))}
            >
              New product
            </Button>
          ) : null}
        </Empty>
      ) : !showList ? null : phone ? (
        <Spin spinning={tableQuery.isFetching}>
          {rows.length === 0 ? (
            tableQuery.isFetched ? (
              emptyText
            ) : null
          ) : (
            <ul className="backroom-cards">
              {rows.map((product) => (
                <li key={product.id}>
                  <Card
                    size="small"
                    className={
                      isDeleting(product.id) ? "backroom-pending-card" : ""
                    }
                    title={
                      <span className="backroom-card-title">
                        {canSelect ? (
                          <Checkbox
                            className="backroom-select"
                            aria-label={`Select ${product.name}`}
                            checked={chosen[product.id] !== undefined}
                            disabled={locked(product.id)}
                            onChange={(event) =>
                              toggle(product, event.target.checked)
                            }
                          />
                        ) : null}
                        {nameCell(product)}
                        <StatusTag status={product.status} />
                      </span>
                    }
                  >
                    <div className="backroom-card-details">
                      <Typography.Text type="secondary">
                        {product.sku} · {product.category.name}
                      </Typography.Text>
                      <span>
                        {formatBaht(product.price)} ·{" "}
                        {variantsText(product.variant_count)}
                      </span>
                      <Typography.Text type="secondary">
                        Updated{" "}
                        <time
                          dateTime={product.updated_at}
                          title={product.updated_at}
                        >
                          {formatUpdated(product.updated_at)}
                        </time>
                      </Typography.Text>
                    </div>
                    <div className="backroom-card-actions">
                      {isDeleting(product.id) ? (
                        undoOrWait(product)
                      ) : (
                        <>
                          {canEdit ? (
                            <LinkButton
                              to={editTo(product)}
                              className="backroom-touch"
                              aria-label={`Edit ${product.name}`}
                              icon={<Icon path={editPath} outline />}
                            >
                              Edit
                            </LinkButton>
                          ) : null}
                          {canDelete && product.status === "draft" ? (
                            <Button
                              danger
                              disabled={deletePaused}
                              className={`backroom-touch${deletePaused ? " backroom-two-line" : ""}`}
                              aria-label={`Delete ${product.name}`}
                              icon={<Icon path={deletePath} outline />}
                              onClick={() => remove(product)}
                            >
                              Delete
                              {deletePaused ? (
                                <Typography.Text
                                  type="secondary"
                                  className="backroom-menu-reason"
                                >
                                  Delete paused
                                </Typography.Text>
                              ) : null}
                            </Button>
                          ) : null}
                        </>
                      )}
                    </div>
                  </Card>
                </li>
              ))}
            </ul>
          )}
          <div className="backroom-card-pager">
            <Typography.Text type="secondary">
              {total(shownTotal)}
            </Typography.Text>
            <Pagination
              simple
              current={currentPage}
              pageSize={pageSize}
              total={shownTotal}
              showSizeChanger={false}
              onChange={(page, size) => {
                setPageSize(size);
                setCurrentPage(page);
              }}
            />
          </div>
          {bar}
        </Spin>
      ) : (
        <div onKeyDown={spaceSorts}>
          {sorters.length > 1 ? (
            <Typography.Text type="secondary" className="backroom-sorted-by">
              {sortSummary(sorters)}
            </Typography.Text>
          ) : null}
          <Table<ProductListItem>
            {...tableProps}
            onChange={onTableChange}
            dataSource={rows}
            rowKey="id"
            rowClassName={(product) =>
              isDeleting(product.id) ? "backroom-pending" : ""
            }
            {...(canSelect
              ? {
                  rowSelection: {
                    type: "checkbox" as const,
                    selectedRowKeys: Object.keys(chosen),
                    preserveSelectedRowKeys: true,
                    onChange: pick,
                    getCheckboxProps: (product: ProductListItem) =>
                      ({
                        disabled: locked(product.id),
                        "aria-label": `Select ${product.name}`,
                      }) as { disabled: boolean },
                  },
                }
              : {})}
            // Rows stay while the next page loads; the table shows its own
            // loading state instead of being replaced.
            loading={tableQuery.isFetching}
            locale={{ emptyText }}
            pagination={
              tableProps.pagination === false
                ? false
                : {
                    ...tableProps.pagination,
                    total: shownTotal,
                    showSizeChanger: true,
                    pageSizeOptions: pageSizes,
                    showTotal: (n) => total(n),
                    hideOnSinglePage: false,
                  }
            }
          >
            <Table.Column<ProductListItem>
              key="sku"
              title="SKU"
              dataIndex="sku"
              className="backroom-nowrap"
              {...sortColumn("sku")}
            />
            <Table.Column<ProductListItem>
              key="name"
              title="Name"
              dataIndex="name"
              render={(_, product) => nameCell(product)}
              {...sortColumn("name")}
            />
            <Table.Column<ProductListItem>
              key="category.name"
              title="Category"
              dataIndex={["category", "name"]}
              {...sortColumn("category.name")}
            />
            <Table.Column<ProductListItem>
              key="status"
              title="Status"
              dataIndex="status"
              render={(status: ProductListItem["status"]) => (
                <StatusTag status={status} />
              )}
              {...sortColumn("status")}
            />
            <Table.Column<ProductListItem>
              key="price"
              title="Price"
              dataIndex="price"
              align="right"
              className="backroom-nowrap"
              render={(value: number) => formatBaht(value)}
              {...sortColumn("price")}
            />
            <Table.Column<ProductListItem>
              title="Variants"
              dataIndex="variant_count"
              align="right"
            />
            <Table.Column<ProductListItem>
              key="updated_at"
              title="Updated"
              dataIndex="updated_at"
              className="backroom-nowrap"
              render={(value: string) => (
                <time dateTime={value} title={value}>
                  {formatUpdated(value)}
                </time>
              )}
              {...sortColumn("updated_at")}
            />
            {canEdit || canDelete ? (
              <Table.Column<ProductListItem>
                title="Actions"
                key="actions"
                width={104}
                className="backroom-actions"
                render={(_, product) =>
                  isDeleting(product.id) ? (
                    undoOrWait(product)
                  ) : (
                    <Space size={4}>
                      {canEdit ? (
                        <LinkButton
                          to={editTo(product)}
                          type="text"
                          aria-label={`Edit ${product.name}`}
                          title="Edit"
                          icon={<Icon path={editPath} outline />}
                        />
                      ) : null}
                      {!canDelete ||
                      product.status !== "draft" ? null : deletePaused ? (
                        // Text, not only a label: it is what a touch user reads.
                        <Typography.Text
                          type="secondary"
                          className="backroom-delete-paused"
                        >
                          Delete paused
                        </Typography.Text>
                      ) : (
                        <Button
                          type="text"
                          danger
                          aria-label={`Delete ${product.name}`}
                          title="Delete"
                          icon={<Icon path={deletePath} outline />}
                          onClick={() => remove(product)}
                        />
                      )}
                    </Space>
                  )
                }
              />
            ) : null}
          </Table>
        </div>
      )}
      <PriceModal
        open={priceOpen}
        selected={chosenList.length}
        pending={busy === "price"}
        failure={priceFailure}
        onSubmit={changePrice}
        onCancel={() => {
          setPriceOpen(false);
          setPriceFailure(undefined);
        }}
      />
    </div>
  );
}
