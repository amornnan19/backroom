import { useApiUrl, useCustomMutation } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Form,
  Grid,
  Input,
  type InputRef,
  Modal,
  Segmented,
  Typography,
} from "antd";
import { useEffect, useRef, useState } from "react";
import type {
  StockAdjustment,
  StockAdjustmentCreate,
  StockLevel,
} from "../../api";
import {
  failureMessage,
  isRequestError,
  rawFieldMessage,
  sentence,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useLeaveGuard, useSessionEnded } from "../products/guard";

type Direction = "add" | "remove";

type Values = {
  direction: Direction;
  quantity: string;
  note: string;
};

const fields = ["quantity", "note"] as const;
const maxQuantity = 1_000_000;
const maxNote = 500;

// The quantity as a number, or the message that says what is wrong with it.
function parseQuantity(text: string | undefined): number | string {
  const value = (text ?? "").trim();
  if (!/^-?\d+$/.test(value)) {
    return "Enter a whole number.";
  }
  const n = Number(value);
  if (n < 1) {
    return "Quantity must be at least 1.";
  }
  if (n > maxQuantity) {
    return "Quantity is too large.";
  }
  return n;
}

// A true minus sign for a negative number.
function formatNumber(n: number): string {
  return n < 0 ? `−${Math.abs(n)}` : String(n);
}

function signed(direction: Direction | undefined, n: number): number {
  return direction === "remove" ? -n : n;
}

// `2 are reserved for orders.`, `1 is reserved for orders.`
function reservedText(reserved: number): string {
  return `${reserved} ${reserved === 1 ? "is" : "are"} reserved for orders.`;
}

// What the API says about the note, as a sentence about the Reason field.
function reasonProblem(raw: string): string {
  return sentence(`Reason ${raw}`);
}

// The adjust form of one stock level, in a modal. It is mounted afresh for
// each opening (the page keys it), so nothing typed before is left in it. The
// save is pessimistic: `useCustomMutation` touches no cache, and the modal
// closes when the server has answered 201, with the level the answer carries
// (`onAdjusted`); the list is read again in the background. A refusal stays in
// the modal with everything that was typed.
export function AdjustModal({
  level,
  open,
  onClose,
  afterClose,
  onAdjusted,
  reread,
}: {
  // The level as the page now has it: it follows the list when that is read
  // again.
  level: StockLevel;
  open: boolean;
  onClose: () => void;
  afterClose: () => void;
  // The level as the server has it after an adjustment, from its answer.
  onAdjusted: (level: StockLevel) => void;
  // Reads the levels again; answers this level as the server now has it, or
  // nothing when it could not be read.
  reread: () => Promise<StockLevel | undefined>;
}) {
  const { notification } = AntdApp.useApp();
  const apiUrl = useApiUrl();
  const phone = Grid.useBreakpoint().sm === false;
  const quantityInput = useRef<InputRef>(null);
  const [form] = Form.useForm<Values>();
  const [alert, setAlert] = useState<string>();
  // Covers the request only; the re-read that follows the answer runs in the
  // background.
  const [isPending, setPending] = useState(false);
  // Set before the request starts and cleared when it settles. React state is
  // not synchronous enough: a second click in the next task, before the form
  // is disabled, sent a second request, and the API is not idempotent.
  const sending = useRef(false);
  // Whether the modal is still on the page, and which submit is the latest: a
  // late answer to a re-read is applied to the form only when both hold.
  const mounted = useRef(true);
  const attempt = useRef(0);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const session = useSessionEnded();
  // Leaving while the request is on its way would lose its answer.
  useLeaveGuard(isPending && !session.ended);
  const { mutateAsync: adjust } = useCustomMutation<
    StockAdjustment,
    RequestError,
    StockAdjustmentCreate
  >();

  const direction = Form.useWatch("direction", form) ?? "add";
  const quantity = Form.useWatch("quantity", form);
  const parsed = parseQuantity(quantity);
  const next =
    typeof parsed === "number"
      ? level.on_hand + signed(direction, parsed)
      : undefined;
  const belowZero = next !== undefined && next < 0;
  // Not negative, but less than the orders have taken.
  const belowReserved =
    next !== undefined && next >= 0 && next < level.reserved;
  const blocked = belowZero || belowReserved;

  function close() {
    if (!isPending) {
      onClose();
    }
  }

  // A 422 on `delta`, worded for the user. `fresh` is the level as the server
  // has it now, or nothing while it is not known.
  function deltaProblem(
    raw: string,
    fresh: StockLevel | undefined,
    asked: number,
  ): string {
    const now = fresh ?? level;
    switch (raw) {
      case "would make stock negative":
        return fresh === undefined
          ? "You cannot remove more than is on hand."
          : now.on_hand + asked >= 0
            ? "Stock changed while you were editing. Check the quantity and try again."
            : `Only ${now.on_hand} on hand now. You cannot remove more than that.`;
      case "would go below reserved stock":
        return `${reservedText(now.reserved)} You cannot go below that.`;
      case "would make stock too large":
        return "That is more stock than can be recorded.";
      case "is too large":
        return "Quantity is too large.";
      case "must not be zero":
        return "Quantity must be at least 1.";
      default:
        return sentence(`Quantity ${raw}`);
    }
  }

  // What a refusal says and where it goes. `quantity` and `note` are fields of
  // the form; `alert` is the alert at the top; `none` is a 401, which ends the
  // session.
  function refusal(
    error: unknown,
    delta: number,
  ):
    | { to: "none" }
    | { to: "alert" | "note"; text: string }
    | { to: "quantity"; text: string; raw: string } {
    if (!isRequestError(error)) {
      return { to: "alert", text: "Could not adjust stock. Try again." };
    }
    if (error.statusCode === 401) {
      return { to: "none" };
    }
    if (error.statusCode === 422) {
      const raw = rawFieldMessage(error, "delta");
      if (raw !== undefined) {
        return {
          to: "quantity",
          text: deltaProblem(raw, undefined, delta),
          raw,
        };
      }
      const note = rawFieldMessage(error, "note");
      if (note !== undefined) {
        return { to: "note", text: reasonProblem(note) };
      }
      if (rawFieldMessage(error, "variant_id") !== undefined) {
        return { to: "alert", text: "This product variant no longer exists." };
      }
    }
    if (error.statusCode === 403 && error.message === "forbidden") {
      return {
        to: "alert",
        text: "You do not have permission to adjust stock.",
      };
    }
    return {
      to: "alert",
      text: failureMessage(error, "Could not adjust stock. Try again."),
    };
  }

  async function submit(values: Values) {
    const n = parseQuantity(values.quantity);
    if (typeof n !== "number" || sending.current) {
      return;
    }
    sending.current = true;
    attempt.current += 1;
    const mine = attempt.current;
    setPending(true);
    setAlert(undefined);
    // Every field starts clean: a field the new answer does not name has no
    // rule of its own that would clear it.
    form.setFields(fields.map((name) => ({ name, errors: [] })));
    const delta = signed(values.direction, n);
    let adjusted: StockLevel;
    try {
      const response = await adjust({
        url: `${apiUrl}/stock-adjustments`,
        method: "post",
        values: {
          variant_id: level.variant.id,
          delta,
          note: values.note.trim(),
        },
        successNotification: false,
        errorNotification: session.watch,
      });
      adjusted = response.data.level;
    } catch (error) {
      sending.current = false;
      if (mounted.current) {
        setPending(false);
      }
      refused(error, delta, mine);
      return;
    }
    sending.current = false;
    // The modal does not wait for the list: the row takes the numbers of the
    // answer, and the list is read again behind it.
    notification.success({
      key: "stock-adjusted",
      message: `Stock adjusted: ${level.variant.sku} now has ${adjusted.on_hand} on hand.`,
    });
    onAdjusted(adjusted);
    void reread();
    setPending(false);
    onClose();
  }

  // Shows the refusal at once, in the wording that needs no fresh number; when
  // the answer says the page is stale, the levels are read again and the
  // sentence is worded again from what the server has now.
  function refused(error: unknown, delta: number, mine: number) {
    const what = refusal(error, delta);
    if (what.to === "none") {
      return;
    }
    if (!mounted.current) {
      // The modal is gone (the user left the page anyway): the refusal stays
      // on screen until it is dismissed.
      notification.error({
        key: "stock-adjust-refused",
        message: `The stock adjustment for ${level.variant.sku} was not saved.`,
        description: what.text,
        duration: 0,
      });
      return;
    }
    if (what.to === "alert") {
      setAlert(what.text);
      return;
    }
    const name = what.to === "note" ? "note" : "quantity";
    form.setFields([{ name, errors: [what.text] }]);
    if (what.to === "quantity" && /^would /.test(what.raw)) {
      void reread().then((fresh) => {
        if (
          fresh === undefined ||
          !mounted.current ||
          attempt.current !== mine ||
          !form.getFieldError("quantity").includes(what.text)
        ) {
          return;
        }
        form.setFields([
          {
            name: "quantity",
            errors: [deltaProblem(what.raw, fresh, delta)],
          },
        ]);
      });
    }
  }

  return (
    <Modal
      open={open}
      title="Adjust stock"
      onCancel={close}
      afterClose={afterClose}
      // After the opening animation, so it works whenever the modal is ready.
      afterOpenChange={(opened) => {
        if (opened) {
          quantityInput.current?.focus();
        }
      }}
      maskClosable={false}
      closable={!isPending}
      keyboard={!isPending}
      destroyOnHidden
      footer={
        <>
          <Button
            className="backroom-touch"
            onClick={close}
            disabled={isPending}
          >
            Cancel
          </Button>
          <Button
            type="primary"
            className={`backroom-touch${blocked ? " backroom-two-line" : ""}`}
            loading={isPending}
            disabled={blocked}
            onClick={() => form.submit()}
          >
            <span style={{ display: "block" }}>Adjust stock</span>
            {blocked ? (
              <span style={{ display: "block", fontSize: 12 }}>
                {belowZero
                  ? "Stock cannot go below zero"
                  : "Stock cannot go below what is reserved"}
              </span>
            ) : null}
          </Button>
        </>
      }
    >
      <Typography.Paragraph style={{ marginBottom: 4 }}>
        <Typography.Text strong>{level.variant.sku}</Typography.Text>
        {" · "}
        {level.variant.name}
      </Typography.Paragraph>
      <Typography.Paragraph
        className="backroom-num"
        style={{ marginBottom: 16 }}
      >
        On hand: {level.on_hand}
        {level.reserved !== 0 ? ` · Reserved: ${level.reserved}` : ""}
      </Typography.Paragraph>
      {alert ? (
        <Alert
          type="error"
          role="alert"
          showIcon
          message={alert}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        noValidate
        disabled={isPending}
        initialValues={{ direction: "add", quantity: "", note: "" }}
        onFinish={(values) => void submit(values)}
      >
        <Form.Item name="direction" label="Change">
          <Segmented<Direction>
            size={phone ? "large" : "middle"}
            disabled={isPending}
            options={[
              { value: "add", label: "Add" },
              { value: "remove", label: "Remove" },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="quantity"
          label="Quantity"
          rules={[
            {
              validator: (_, value: string | undefined) => {
                const result = parseQuantity(value);
                return typeof result === "number"
                  ? Promise.resolve()
                  : Promise.reject(new Error(result));
              },
            },
          ]}
        >
          <Input ref={quantityInput} autoComplete="off" inputMode="numeric" />
        </Form.Item>
        <Typography.Paragraph
          className="backroom-num"
          {...(blocked ? { type: "danger" as const } : {})}
          style={{ marginTop: -8 }}
        >
          <span style={{ display: "block" }}>
            New on hand: {next === undefined ? "—" : formatNumber(next)}
          </span>
          {belowZero ? (
            <span style={{ display: "block" }}>This is below zero.</span>
          ) : null}
          {belowReserved ? (
            <span style={{ display: "block" }}>
              {next} left; {reservedText(level.reserved)}
            </span>
          ) : null}
        </Typography.Paragraph>
        <Form.Item
          name="note"
          label="Reason"
          rules={[
            {
              validator: (_, value: string | undefined) => {
                const text = (value ?? "").trim();
                if (text === "") {
                  return Promise.reject(new Error("Reason is required."));
                }
                return [...text].length > maxNote
                  ? Promise.reject(
                      new Error("Reason must be 500 characters or fewer."),
                    )
                  : Promise.resolve();
              },
            },
          ]}
        >
          <Input.TextArea
            rows={3}
            showCount={{
              formatter: ({ count }) => `${count} / ${maxNote}`,
            }}
          />
        </Form.Item>
      </Form>
    </Modal>
  );
}
