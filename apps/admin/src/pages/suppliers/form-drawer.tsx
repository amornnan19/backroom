import { useDrawerForm } from "@refinedev/antd";
import { useInvalidate, type BaseKey } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Drawer,
  Form,
  Grid,
  Input,
  Space,
  Spin,
  type InputRef,
} from "antd";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import type { Supplier, SupplierCreate, SupplierUpdate } from "../../api";
import { failureMessage, fieldMessage, isRequestError } from "../../api/errors";
import type { RequestError } from "../../api/http";

// The create and the edit drawer of the suppliers list. Refine's
// `useDrawerForm` has one action per instance. The create drawer is a hook the
// list page calls once (`useSupplierDrawer("create")`). The edit drawer is a
// component, mounted only while there is a supplier to edit: `useForm` in the
// edit action warns when it has no id, and a form with nothing to edit has no
// business being on the page.

type Action = "create" | "edit";

// What the form holds; the request body is built from it in `bodyFor`.
type FormValues = Partial<SupplierCreate>;

const fields = ["name", "phone", "email"] as const;
type Field = (typeof fields)[number];
const errorKey = "supplier-error";

const clean = (value: string | null | undefined) => (value ?? "").trim();

// The body of a create: a blank phone or email is left out.
function createBody(values: FormValues): SupplierCreate {
  const body: SupplierCreate = { name: clean(values.name) };
  for (const field of ["phone", "email"] as const) {
    if (clean(values[field]) !== "") {
      body[field] = clean(values[field]);
    }
  }
  return body;
}

// The body of an edit: `version` and only the fields that differ from the
// record the form was filled from (a blanked phone or email is sent as null,
// which clears it). `undefined` when nothing changed.
function updateBody(
  values: FormValues,
  record: Supplier,
): SupplierUpdate | undefined {
  const body: SupplierUpdate = { version: record.version };
  let changed = false;
  if (clean(values.name) !== record.name) {
    body.name = clean(values.name);
    changed = true;
  }
  for (const field of ["phone", "email"] as const) {
    if (clean(values[field]) !== clean(record[field])) {
      body[field] = clean(values[field]) === "" ? null : clean(values[field]);
      changed = true;
    }
  }
  return changed ? body : undefined;
}

type DrawerOptions = {
  // The supplier to edit (edit only).
  id?: BaseKey;
  // Open from the first render, for a drawer that is mounted to be shown.
  defaultVisible?: boolean;
  // The drawer has finished closing (its animation is over).
  onClosed?: () => void;
};

export function useSupplierDrawer(
  action: Action,
  { id, defaultVisible, onClosed }: DrawerOptions = {},
) {
  const { notification, modal } = AntdApp.useApp();
  const invalidate = useInvalidate();
  const screens = Grid.useBreakpoint();
  const drawer = useDrawerForm<
    Supplier,
    RequestError,
    SupplierCreate | SupplierUpdate
  >({
    resource: "suppliers",
    action,
    ...(id !== undefined ? { id } : {}),
    ...(defaultVisible ? { defaultVisible } : {}),
    mutationMode: "pessimistic",
    redirect: false,
    // Nothing is refetched after the mutation settles: a failed save would
    // refetch the open record and refill the form before the user chose to
    // reload, and a 401 would refetch the list into a second sign-out. A
    // successful save refreshes the list itself (`submit`).
    invalidates: [],
    // The drawer asks `Discard changes?` itself (see `requestClose`), and the
    // API's messages are worded as sentences below.
    warnWhenUnsavedChanges: false,
    disableServerSideValidation: true,
    successNotification: () => ({
      type: "success",
      message: action === "create" ? "Supplier created." : "Supplier saved.",
    }),
    errorNotification: false,
    // `gcTime: 0` drops the record when the drawer closes, so the next edit
    // never starts from a stale copy (and a stale `version`).
    queryOptions: { retry: false, gcTime: 0 },
  });
  const { form, query } = drawer;
  const open = drawer.drawerProps.open === true;
  const nameInput = useRef<InputRef>(null);
  // Someone else saved this supplier first (a 409): shown at the top of the
  // drawer until the user reloads or leaves.
  const [conflict, setConflict] = useState(false);
  const [reloading, setReloading] = useState(false);
  const [dirty, setDirty] = useState(false);
  const record = query?.data?.data;
  const loadFailed = action === "edit" && query?.isError === true;
  const editLoading =
    action === "edit" && query?.isFetching === true && !record;

  function isDirty() {
    const values = form.getFieldsValue() as FormValues;
    return fields.some(
      (field) => clean(values[field]) !== clean(record?.[field]),
    );
  }

  // While the form holds changes, closing or reloading the tab asks the
  // browser's own question. In-app closes ask `Discard changes?` instead.
  useEffect(() => {
    if (!open || !dirty) {
      return;
    }
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [open, dirty]);

  // Ant Design validates only fields that have `rules`, so a message the API
  // put on `phone` or `email` would stay for good: it is cleared when the
  // field changes and before every submit.
  function clearErrors(names: readonly Field[] = fields) {
    form.setFields(names.map((name) => ({ name, errors: [] })));
  }

  function refreshList() {
    void invalidate({ resource: "suppliers", invalidates: ["list", "many"] });
  }

  function finish() {
    notification.destroy(errorKey);
    setConflict(false);
    setDirty(false);
    form.resetFields();
    drawer.close();
  }

  function requestClose() {
    if (!isDirty()) {
      finish();
      return;
    }
    modal.confirm({
      title: "Discard changes?",
      okText: "Discard",
      okButtonProps: { danger: true },
      cancelText: "Keep editing",
      onOk: finish,
    });
  }

  // Refills the open form from the server, after the user chose to.
  async function reload() {
    setReloading(true);
    try {
      const fresh = await query?.refetch();
      if (!fresh) {
        return;
      }
      if (fresh.data) {
        form.setFields(
          fields.map((name) => ({
            name,
            value: fresh.data.data[name] ?? "",
            errors: [],
          })),
        );
        setConflict(false);
        setDirty(false);
        refreshList();
      } else if (isRequestError(fresh.error)) {
        notification.error({
          key: errorKey,
          message: failureMessage(
            fresh.error,
            "Could not reload the supplier. Try again.",
          ),
        });
      }
    } finally {
      setReloading(false);
    }
  }

  function report(error: unknown) {
    const failure: RequestError = isRequestError(error)
      ? error
      : { statusCode: 0, message: "Network error" };
    // A 401 was already handed to Refine's `onError`: the session ends.
    if (failure.statusCode === 401) {
      return;
    }
    if (failure.statusCode === 409 && action === "edit") {
      setConflict(true);
      return;
    }
    if (failure.statusCode === 404) {
      finish();
      notification.error({
        key: errorKey,
        message: "This supplier no longer exists.",
      });
      return;
    }
    if (failure.statusCode === 422) {
      const fieldErrors = fields.flatMap((name) => {
        const message = fieldMessage(failure, name);
        return message ? [{ name, errors: [message] }] : [];
      });
      if (fieldErrors.length > 0) {
        form.setFields(fieldErrors);
        return;
      }
    }
    notification.error({
      key: errorKey,
      message: failureMessage(
        failure,
        "Could not save the supplier. Try again.",
      ),
    });
  }

  async function submit(values: FormValues) {
    clearErrors();
    const body =
      action === "create"
        ? createBody(values)
        : record && updateBody(values, record);
    if (!body) {
      finish(); // nothing changed: no request, no new version
      return;
    }
    try {
      await drawer.onFinish(body);
      refreshList();
      finish();
    } catch (error) {
      report(error);
    }
  }

  function save() {
    clearErrors();
    form.submit();
  }

  // Several fields and no submit button: the browser would not submit on
  // Enter by itself. Not while an IME is composing (Thai, Japanese), and not
  // while there is nothing to save yet or a save is running.
  function submitOnEnter(event: KeyboardEvent<HTMLFormElement>) {
    if (
      event.key !== "Enter" ||
      event.nativeEvent.isComposing ||
      event.defaultPrevented
    ) {
      return;
    }
    event.preventDefault();
    if (!(action === "edit" && !record) && !drawer.mutation.isPending) {
      save();
    }
  }

  const node = (
    <Drawer
      {...drawer.drawerProps}
      title={action === "create" ? "New supplier" : "Edit supplier"}
      width={screens.sm === false ? "100%" : 420}
      onClose={requestClose}
      afterOpenChange={(opened) => {
        if (opened) {
          nameInput.current?.focus();
        } else {
          onClosed?.();
        }
      }}
      footer={
        <Space style={{ display: "flex", justifyContent: "flex-end" }}>
          <Button onClick={requestClose}>Cancel</Button>
          <Button
            type="primary"
            loading={drawer.mutation.isPending}
            disabled={action === "edit" && !record}
            onClick={save}
          >
            Save
          </Button>
        </Space>
      }
    >
      {conflict ? (
        <Alert
          type="warning"
          showIcon
          message="This supplier was changed by someone else."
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
      {loadFailed ? (
        <Alert
          type="error"
          showIcon
          message="Could not load this supplier."
          action={
            <Button size="small" onClick={() => void query?.refetch()}>
              Retry
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Spin spinning={editLoading}>
        <Form
          {...drawer.formProps}
          // Each drawer has its own field ids: both stay in the page.
          name={`supplier-${action}`}
          layout="vertical"
          requiredMark={false}
          onFinish={submit}
          onValuesChange={(changed) => {
            clearErrors(Object.keys(changed) as Field[]);
            setDirty(isDirty());
          }}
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
              { max: 200, message: "Name must be at most 200 characters." },
            ]}
          >
            <Input ref={nameInput} autoComplete="off" />
          </Form.Item>
          <Form.Item name="phone" label="Phone">
            <Input type="tel" autoComplete="off" />
          </Form.Item>
          <Form.Item name="email" label="Email">
            <Input type="email" autoComplete="off" />
          </Form.Item>
        </Form>
      </Spin>
    </Drawer>
  );

  return { show: drawer.show, node };
}

// The edit drawer for one supplier: mounted when the user chose a row, opened
// at once, and `onClosed` unmounts it again once it has closed.
export function EditSupplierDrawer({
  id,
  onClosed,
}: {
  id: BaseKey;
  onClosed: () => void;
}) {
  const { node } = useSupplierDrawer("edit", {
    id,
    defaultVisible: true,
    onClosed,
  });
  return node;
}
