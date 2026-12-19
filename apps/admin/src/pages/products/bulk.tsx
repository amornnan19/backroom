import { Alert, Button, Spin, Typography } from "antd";
import type { ProductListItem } from "../../api";
import { failureMessage, rawFieldMessage } from "../../api/errors";
import type { RequestError } from "../../api/http";

// The bulk actions of the products list (spec 5.1): what the bar shows and how
// a refusal of the API is worded. The list owns the selection and the requests.

// The API takes at most this many products in one bulk request, and the data
// provider would split a longer list into several, which would break
// all-or-nothing, so the screen never sends more.
export const maxBulk = 500;

// What the selection remembers about a product, so that the bar and the
// refusals can name products that are on another page.
export type Chosen = {
  id: string;
  name: string;
  status: ProductListItem["status"];
};

export type BulkAction = "price" | "archive" | "delete";

export function count(n: number): string {
  return n === 1 ? "1 product" : `${n} products`;
}

// The API's reason for refusing one product, as a clause that follows its name.
const clauses: Record<string, string> = {
  "would make a variant price negative":
    "the new price would make a variant price negative",
  "price is too large": "the new price is too large",
  "does not exist": "no longer exists",
};

// One line per product the API refused (`ids.<i>` of a 422), in the order the
// products were sent.
export function refusalLines(error: RequestError, sent: Chosen[]): string[] {
  const lines: string[] = [];
  sent.forEach((item, i) => {
    const message = rawFieldMessage(error, `ids.${i}`);
    if (message !== undefined) {
      lines.push(`“${item.name}”: ${clauses[message] ?? message}`);
    }
  });
  return lines;
}

// What a failed bulk request tells the user: the title, then a line for each
// refused product, or one sentence when the request failed some other way.
export type Failure = { title: string; lines: string[]; text?: string };

export function failureOf(
  error: RequestError,
  sent: Chosen[],
  title: string,
): Failure {
  const lines = error.statusCode === 422 ? refusalLines(error, sent) : [];
  return lines.length > 0
    ? { title, lines }
    : { title, lines, text: failureMessage(error, "Try again.") };
}

export function FailureAlert({
  failure,
  onClose,
  style,
}: {
  failure: Failure;
  onClose?: () => void;
  style?: React.CSSProperties;
}) {
  return (
    <Alert
      type="error"
      showIcon
      {...(onClose ? { closable: true, onClose } : {})}
      message={failure.title}
      description={
        failure.lines.length > 0 ? (
          <ul className="backroom-refusals">
            {failure.lines.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        ) : (
          failure.text
        )
      }
      {...(style ? { style } : {})}
    />
  );
}

type BarProps = {
  selected: number;
  phone: boolean;
  // A selected product is not a draft: it cannot be deleted.
  hasNonDraft: boolean;
  // A single-row delete is pending, so a bulk one cannot start.
  rowDeleting: boolean;
  // A selected product is in a single-row delete that is pending: changing it
  // now would race the delete.
  selectedDeleting: boolean;
  // The action whose request is on its way, or whose delete is pending.
  busy: BulkAction | undefined;
  // While a bulk delete is pending: can it still be undone?
  deleting: "undo" | "sending" | undefined;
  // What the user may do: Change price and Archive need `edit`, Delete needs
  // `delete`; an action they may not do is absent.
  canEdit: boolean;
  canDelete: boolean;
  onPrice: () => void;
  onArchive: () => void;
  onDelete: () => void;
  onUndo: () => void;
  onClear: () => void;
};

// A button that says why it is disabled on a second line of its own: a tooltip
// cannot be read on a touch screen.
function Action({
  label,
  reason,
  loading,
  danger,
  disabled,
  phone,
  onClick,
}: {
  label: string;
  reason: string | undefined;
  loading: boolean;
  danger?: boolean;
  disabled: boolean;
  phone: boolean;
  onClick: () => void;
}) {
  const why = disabled && !loading ? reason : undefined;
  return (
    <Button
      danger={danger === true}
      loading={loading}
      disabled={disabled}
      className={[phone ? "backroom-touch" : "", why ? "backroom-two-line" : ""]
        .filter(Boolean)
        .join(" ")}
      onClick={onClick}
    >
      {label}
      {why ? (
        <Typography.Text type="secondary" className="backroom-menu-reason">
          {why}
        </Typography.Text>
      ) : null}
    </Button>
  );
}

export function BulkBar({
  selected,
  phone,
  hasNonDraft,
  rowDeleting,
  selectedDeleting,
  busy,
  deleting,
  canEdit,
  canDelete,
  onPrice,
  onArchive,
  onDelete,
  onUndo,
  onClear,
}: BarProps) {
  const tooMany = selected > maxBulk;
  const waiting = busy !== undefined;
  const limit = tooMany ? `Select at most ${maxBulk} products` : undefined;
  const changeReason =
    limit ?? (selectedDeleting ? "A delete is pending" : undefined);
  const changeBlocked = tooMany || selectedDeleting;
  // The box is always there at 576 px and wider, so the table below never
  // moves when a selection starts or the phase changes.
  return (
    <div
      role="region"
      aria-label="Bulk actions"
      className={`backroom-bulk-bar${phone ? " backroom-bulk-bar-phone" : ""}`}
    >
      {selected === 0 ? (
        <Typography.Text type="secondary">
          Select products to change their price, archive or delete them.
        </Typography.Text>
      ) : (
        <span aria-live="polite" className="backroom-bulk-count">
          {deleting
            ? `Deleting ${count(selected)}…`
            : tooMany
              ? `${selected} selected — deselect ${selected - maxBulk}`
              : `${selected} selected`}
        </span>
      )}
      {deleting === "undo" ? (
        <Button
          // Delete left the bar when it was pressed: put focus on what
          // replaced it.
          autoFocus
          className={phone ? "backroom-touch" : ""}
          onClick={onUndo}
        >
          Undo
        </Button>
      ) : selected === 0 ? null : deleting === "sending" ? (
        <span role="status" aria-label="Deleting">
          <Spin size="small" />
        </span>
      ) : (
        <>
          {canEdit ? (
            <>
              <Action
                label="Change price"
                reason={changeReason}
                loading={busy === "price"}
                disabled={waiting || changeBlocked}
                phone={phone}
                onClick={onPrice}
              />
              <Action
                label="Archive"
                reason={changeReason}
                loading={busy === "archive"}
                disabled={waiting || changeBlocked}
                phone={phone}
                onClick={onArchive}
              />
            </>
          ) : null}
          {canDelete ? (
            <Action
              label="Delete"
              danger
              reason={
                limit ??
                (hasNonDraft
                  ? "Only drafts can be deleted"
                  : rowDeleting
                    ? "Another delete is pending"
                    : undefined)
              }
              loading={false}
              disabled={waiting || tooMany || hasNonDraft || rowDeleting}
              phone={phone}
              onClick={onDelete}
            />
          ) : null}
          <Button
            type="link"
            className={phone ? "backroom-touch" : ""}
            onClick={onClear}
          >
            Clear selection
          </Button>
        </>
      )}
    </div>
  );
}
