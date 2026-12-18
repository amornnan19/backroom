import { Alert, Button, Form, Input, Modal, type InputRef } from "antd";
import { useRef, useState, type KeyboardEvent } from "react";

// The one-field dialog of the categories page: `New category`, `New
// subcategory of <parent>` and `Rename category`. The page decides what saving
// means (it owns the tree and the requests) and answers with an `Outcome`; the
// dialog only shows it.

export type Outcome =
  // Done: the dialog closes (the page has said what there was to say).
  | { kind: "done" }
  // The API refused the name: its message goes under the field.
  | { kind: "field"; message: string }
  // Someone else changed the category first (409).
  | { kind: "conflict" }
  // The request failed in a way the page has already told the user about.
  | { kind: "failed" };

type Props = {
  title: string;
  initialName: string;
  onSubmit: (name: string) => Promise<Outcome>;
  // Another change is in flight (a move, a rename): Save waits for it.
  pending?: boolean;
  // `Reload` of the conflict alert: the category's current name, "gone" when
  // it no longer exists, or "failed" when the tree could not be read.
  onReload?: () => Promise<{ name: string } | "gone" | "failed">;
  // The dialog has finished closing (its animation is over).
  onClosed: () => void;
};

type Values = { name?: string };

const clean = (value: string | undefined) => (value ?? "").trim();

// The API counts characters of the trimmed name, not UTF-16 units.
const length = (value: string | undefined) => [...clean(value)].length;

export function NameModal({
  title,
  initialName,
  onSubmit,
  pending = false,
  onReload,
  onClosed,
}: Props) {
  const [form] = Form.useForm<Values>();
  const nameInput = useRef<InputRef>(null);
  const [open, setOpen] = useState(true);
  const [saving, setSaving] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [conflict, setConflict] = useState(false);

  function clearErrors() {
    form.setFields([{ name: "name", errors: [] }]);
  }

  async function submit(values: Values) {
    clearErrors();
    setSaving(true);
    try {
      const outcome = await onSubmit(clean(values.name));
      if (outcome.kind === "done") {
        setOpen(false);
      } else if (outcome.kind === "field") {
        form.setFields([{ name: "name", errors: [outcome.message] }]);
      } else if (outcome.kind === "conflict") {
        setConflict(true);
      }
    } finally {
      setSaving(false);
    }
  }

  function save() {
    if (saving || pending) {
      return;
    }
    clearErrors();
    form.submit();
  }

  async function reload() {
    setReloading(true);
    try {
      const fresh = await onReload?.();
      if (fresh === "gone") {
        setOpen(false); // the page says so
      } else if (fresh && fresh !== "failed") {
        form.setFields([{ name: "name", value: fresh.name, errors: [] }]);
        setConflict(false);
      }
    } finally {
      setReloading(false);
    }
  }

  // One field and no submit button: the browser would not submit on Enter by
  // itself. Not while an IME is composing (Thai, Japanese), and not while a
  // save is running.
  function submitOnEnter(event: KeyboardEvent<HTMLFormElement>) {
    if (
      event.key !== "Enter" ||
      event.nativeEvent.isComposing ||
      event.defaultPrevented
    ) {
      return;
    }
    event.preventDefault();
    if (!saving && !pending) {
      save();
    }
  }

  return (
    <Modal
      title={title}
      open={open}
      onCancel={() => setOpen(false)}
      afterOpenChange={(opened) => {
        if (opened) {
          nameInput.current?.focus();
        }
      }}
      afterClose={onClosed}
      footer={
        <>
          <Button onClick={() => setOpen(false)}>Cancel</Button>
          <Button type="primary" loading={saving || pending} onClick={save}>
            Save
          </Button>
        </>
      }
    >
      {conflict ? (
        <Alert
          type="warning"
          showIcon
          message="This category was changed by someone else."
          description="Reload to see the latest version. Your unsaved changes will be lost."
          action={
            <Button
              size="small"
              type="primary"
              loading={reloading}
              onClick={() => void reload()}
            >
              Reload
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Form
        form={form}
        name="category-name"
        layout="vertical"
        requiredMark={false}
        initialValues={{ name: initialName }}
        onFinish={submit}
        onValuesChange={clearErrors}
        onKeyDown={submitOnEnter}
      >
        <Form.Item
          name="name"
          label="Name"
          rules={[
            {
              required: true,
              whitespace: true,
              message: "Name is required.",
            },
            {
              // The trimmed name, as the API counts it.
              validator: (_, value: string | undefined) =>
                length(value) > 100
                  ? Promise.reject(
                      new Error("Name must be at most 100 characters."),
                    )
                  : Promise.resolve(),
            },
          ]}
        >
          <Input ref={nameInput} autoComplete="off" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
