import { Button, Form, Input, Modal, Radio, type InputRef } from "antd";
import { useRef, useState, type KeyboardEvent } from "react";
import { count, FailureAlert, type Failure } from "./bulk";
import { messages, priceError } from "./model";
import { toSatang } from "../../money";

// The dialog of `Change price` in the bulk bar: a new price for every selected
// product, or a change by a percentage. The page owns the request; this only
// reads the answer, tells what is wrong with it before any request, and shows
// the refusal the page hands back.

export type PriceChange = { price: number } | { price_percent: number };

type Mode = "price" | "percent";

const percentMessages = {
  shape: "Enter a percentage like -10 or 12.5.",
  range: "Percentage must be between -99 and 1000.",
};

const percentShape = /^-?\d+(\.\d{1,2})?$/;

function percentError(text: string): string | undefined {
  const value = text.trim();
  if (!percentShape.test(value)) {
    return percentMessages.shape;
  }
  const n = Number(value);
  return n < -99 || n > 1000 ? percentMessages.range : undefined;
}

type Props = {
  open: boolean;
  // How many products are selected.
  selected: number;
  pending: boolean;
  // The refusal of the last attempt, shown inside the dialog.
  failure: Failure | undefined;
  onSubmit: (change: PriceChange) => void;
  onCancel: () => void;
};

export function PriceModal({
  open,
  selected,
  pending,
  failure,
  onSubmit,
  onCancel,
}: Props) {
  const [mode, setMode] = useState<Mode>("price");
  const [amount, setAmount] = useState("");
  const [percent, setPercent] = useState("");
  const [shown, setShown] = useState<string>();
  const [wasOpen, setWasOpen] = useState(open);
  const input = useRef<InputRef>(null);

  // A dialog opened again starts empty.
  if (open !== wasOpen) {
    setWasOpen(open);
    if (open) {
      setMode("price");
      setAmount("");
      setPercent("");
      setShown(undefined);
    }
  }

  function submit() {
    if (pending) {
      return;
    }
    const problem =
      mode === "price"
        ? priceError(amount, messages.priceNegative)
        : percentError(percent);
    setShown(problem);
    if (problem !== undefined) {
      return;
    }
    onSubmit(
      mode === "price"
        ? { price: toSatang(amount)! }
        : { price_percent: Number(percent.trim()) },
    );
  }

  // Enter in the field submits, unless an IME is composing (Thai).
  function submitOnEnter(event: KeyboardEvent<HTMLElement>) {
    if (
      event.key === "Enter" &&
      !event.nativeEvent.isComposing &&
      !event.defaultPrevented
    ) {
      event.preventDefault();
      submit();
    }
  }

  return (
    <Modal
      title={`Change price of ${count(selected)}`}
      open={open}
      destroyOnHidden
      closable={!pending}
      keyboard={!pending}
      maskClosable={!pending}
      onCancel={onCancel}
      afterOpenChange={(opened) => {
        if (opened) {
          input.current?.focus();
        }
      }}
      footer={
        <>
          <Button disabled={pending} onClick={onCancel}>
            Cancel
          </Button>
          <Button type="primary" loading={pending} onClick={submit}>
            Change price
          </Button>
        </>
      }
    >
      {failure ? (
        <FailureAlert failure={failure} style={{ marginBottom: 16 }} />
      ) : null}
      <Form layout="vertical" requiredMark={false} disabled={pending}>
        <Form.Item>
          <Radio.Group
            value={mode}
            onChange={(event) => {
              setMode(event.target.value as Mode);
              setShown(undefined);
            }}
            options={[
              { value: "price", label: "Set price to" },
              { value: "percent", label: "Change by percentage" },
            ]}
          />
        </Form.Item>
        {mode === "price" ? (
          <Form.Item
            key="price"
            label="Price"
            validateStatus={shown ? "error" : ""}
            help={shown}
          >
            <Input
              ref={input}
              prefix="฿"
              inputMode="decimal"
              autoComplete="off"
              placeholder="0.00"
              aria-label="Price"
              value={amount}
              onChange={(event) => {
                setAmount(event.target.value);
                setShown(undefined);
              }}
              onKeyDown={submitOnEnter}
            />
          </Form.Item>
        ) : (
          <Form.Item
            key="percent"
            label="Percentage"
            validateStatus={shown ? "error" : ""}
            help={shown}
            extra="Use a negative number to lower prices."
          >
            <Input
              ref={input}
              suffix="%"
              inputMode="decimal"
              autoComplete="off"
              placeholder="-10"
              aria-label="Percentage"
              value={percent}
              onChange={(event) => {
                setPercent(event.target.value);
                setShown(undefined);
              }}
              onKeyDown={submitOnEnter}
            />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}
