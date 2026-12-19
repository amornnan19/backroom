import { useOne, useUpdate } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Form,
  Grid,
  Result,
  Skeleton,
  Typography,
} from "antd";
import { useEffect, useRef, useState } from "react";
import { Link, useParams } from "react-router";
import type { Product, ProductImage, ProductUpdate } from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  rawFieldMessage,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useAccess } from "../../access";
import { useBranchPath } from "../../branch";
import { formatAmount } from "../../money";
import { useCategoryChoices } from "./categories";
import { ProductFields } from "./fields";
import { useLeaveGuard, useSessionEnded } from "./guard";
import {
  patchBody,
  toFormValues,
  toWire,
  toWireUnchecked,
  type FormValues,
  type Wire,
} from "./model";
import { useProductForm } from "./use-product-form";

// Changes are saved by themselves once the form has been quiet this long.
export const autoSaveDelayMs = 1500;

const errorKey = "product-error";

// Refine's `useForm({ autoSave })` was not used: its save is a debounced
// `update` that sends the values it is given. It does not keep one request in
// flight at a time, cannot be flushed (`Save now`), does not look at whether
// the form is valid, and leaves it to the caller to work out what changed and
// which `version` to send. The page does all of that itself on top of
// `useUpdate`, which is what `useForm` calls too.

type Saved = {
  version: number;
  wire: Wire;
  name: string;
  image: ProductImage | undefined;
};

// What the server holds is taken as it is: the form's rules are for what the
// user types, and a stored product that fails them must still open.
function savedOf(product: Product): Saved {
  const wire = toWireUnchecked(toFormValues(product));
  return {
    version: product.version,
    wire,
    name: product.name,
    image: product.image ?? undefined,
  };
}

export function ProductEditPage() {
  const { id = "" } = useParams();
  const branchPath = useBranchPath();
  const { notification } = AntdApp.useApp();
  const { query } = useOne<Product, RequestError>({
    resource: "products",
    id,
    // The record is read afresh each time the page opens: the `version` it
    // holds must be the server's, not a cached copy's.
    queryOptions: { retry: false, gcTime: 0, enabled: id !== "" },
    errorNotification: false,
  });
  // Bumped when the user chooses to reload: the editor starts over on the
  // record that was read again.
  const [generation, setGeneration] = useState(0);
  const [gone, setGone] = useState(false);
  const product = query.data?.data;
  const failure = query.error;

  // Resolves `true` when the answer was a 401: the session has ended.
  async function reload(): Promise<boolean> {
    const fresh = await query.refetch();
    if (!fresh.isError) {
      setGeneration((n) => n + 1);
      return false;
    }
    if (fresh.error?.statusCode === 401) {
      return true;
    }
    if (fresh.error?.statusCode === 404) {
      setGone(true);
      return false;
    }
    notification.error({
      key: errorKey,
      message: failureMessage(
        fresh.error ?? { statusCode: 0, message: "Network error" },
        "Could not reload the product. Try again.",
      ),
    });
    return false;
  }

  if (gone || (!product && failure?.statusCode === 404)) {
    return (
      <Result
        status="404"
        title="This product no longer exists."
        extra={<Link to={branchPath("/products")}>Back to products</Link>}
      />
    );
  }
  if (product) {
    return (
      <ProductEditor
        key={`${product.id}-${generation}`}
        product={product}
        reload={reload}
      />
    );
  }
  if (failure && failure.statusCode !== 401) {
    return (
      <Alert
        type="error"
        showIcon
        message={
          isUnreachable(failure)
            ? unreachableText
            : "Could not load this product."
        }
        action={
          <Button size="small" onClick={() => void query.refetch()}>
            Retry
          </Button>
        }
      />
    );
  }
  return (
    <div style={{ maxWidth: 880 }} aria-busy="true">
      <Skeleton.Input active style={{ width: 280, marginBottom: 24 }} />
      <Card>
        <Skeleton active paragraph={{ rows: 8 }} />
      </Card>
    </div>
  );
}

type EditorProps = {
  product: Product;
  // Reads the product again and starts the editor over on it; resolves `true`
  // when the session has ended instead.
  reload: () => Promise<boolean>;
};

function ProductEditor({ product, reload }: EditorProps) {
  const branchPath = useBranchPath();
  // The session ended (a 401 from a save or a reload): Refine is about to
  // navigate to the login page, and a leave prompt would swallow that.
  const session = useSessionEnded();
  const { mutateAsync: updateProduct } = useUpdate<
    Product,
    RequestError,
    ProductUpdate
  >();
  const choices = useCategoryChoices();
  const canCost = useAccess().can("products", "view_cost");
  const [initial] = useState(() => toFormValues(product));
  const pf = useProductForm(initial, "edit", canCost);
  // Without the permission the key is never sent, whatever the form holds (it
  // can be lost while the page is open).
  const costOf = (values: FormValues): FormValues =>
    canCost ? values : { ...values, cost_price: undefined };

  // The last product the server confirmed: what the form is compared with,
  // and the `version` the next save sends. The ref is read by the save, which
  // can run from a timer or after another save, the state is read by the page.
  const [saved, setSaved] = useState(() => savedOf(product));
  const savedRef = useRef(saved);
  const [saving, setSaving] = useState(false);
  // Only one save is in flight; a change that wants one meanwhile sets
  // `queued`, and the save that is running starts the next when it is done.
  const inFlight = useRef(false);
  const queued = useRef(false);
  // The values a save failed for. The page does not send the same values
  // again by itself; the next change, or Retry, does.
  const [failedFor, setFailedFor] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const conflictRef = useRef(false);
  const [reloading, setReloading] = useState(false);
  const [gone, setGone] = useState(false);
  const goneRef = useRef(false);
  const [problem, setProblem] = useState<string>();
  const [inUse, setInUse] = useState(false);
  // The session ended (a 401 from a save or a reload): Refine is about to
  // navigate to the login page, and a leave prompt would swallow that.
  const phone = Grid.useBreakpoint().sm === false;
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const wire = toWire(costOf(pf.values));
  const changes = wire ? patchBody(wire, saved.wire) : undefined;
  const unsaved = !pf.valid || changes !== undefined;
  const signature = JSON.stringify(pf.values);
  useLeaveGuard((unsaved || saving || pf.uploading) && !session.ended);

  const saveRef = useRef<() => Promise<void>>(undefined);

  // The cost price was refused and the permission is gone: what failed is
  // sent again without it, so the save is no longer "failed for" these values.
  const [costGone, setCostGone] = useState(false);
  if (!canCost && !costGone) {
    setCostGone(true);
    setFailedFor(undefined);
  }

  // The rows the server has just stored take their ids, or the next save
  // would send them as new rows again.
  function adoptIds(fresh: Product, sentWire: Wire) {
    const idOfSku = new Map(fresh.variants.map((item) => [item.sku, item.id]));
    const idOfKey = new Map<string, string>();
    for (const item of sentWire.variants) {
      const id = item.id ?? idOfSku.get(item.sku);
      if (id !== undefined) {
        idOfKey.set(item.key, id);
      }
    }
    const rows = pf.form.getFieldValue("variants") as FormValues["variants"];
    if (rows.some((row) => row.id === undefined && idOfKey.has(row.key))) {
      pf.form.setFieldValue(
        "variants",
        rows.map((row) =>
          row.id === undefined && idOfKey.has(row.key)
            ? { ...row, id: idOfKey.get(row.key) }
            : row,
        ),
      );
      pf.sync();
    }
  }

  function fail(
    error: unknown,
    sent: FormValues,
    sentWire: Wire,
    keys: string[],
  ) {
    const failure: RequestError = isRequestError(error)
      ? error
      : { statusCode: 0, message: "Network error" };
    // A 401 was handed to Refine's `onError`: the session ends.
    if (failure.statusCode === 401) {
      session.markEnded();
      return;
    }
    const now = JSON.stringify(sent);
    if (failure.statusCode === 409 && failure.message === "record is in use") {
      putBackRemovedVariants(sentWire);
      setInUse(true);
      return;
    }
    if (
      failure.statusCode === 409 &&
      failure.message === "record was changed by someone else"
    ) {
      conflictRef.current = true;
      setConflict(true);
      return;
    }
    if (failure.statusCode === 404) {
      goneRef.current = true;
      setGone(true);
      return;
    }
    setFailedFor(now);
    const imageProblem =
      failure.statusCode === 422
        ? rawFieldMessage(failure, "image_upload_id")
        : undefined;
    if (imageProblem !== undefined) {
      // The API does not know the image that was sent: the saved one comes
      // back, so the form does not hold a value that can never be saved.
      putBackImage(sent.image);
      setProblem(`The image ${imageProblem}. The saved image was put back.`);
    }
    if (failure.statusCode === 422 && pf.report(failure, sent, keys)) {
      return;
    }
    setProblem(
      failureMessage(failure, "Could not save the product. Try again."),
    );
  }

  // The saved image replaces the one that was sent, unless the user has chosen
  // another since.
  function putBackImage(sentImage: FormValues["image"]) {
    const current = pf.form.getFieldValue("image") as FormValues["image"];
    if (current?.id === sentImage?.id) {
      pf.form.setFieldValue("image", savedRef.current.image);
      pf.sync();
    }
  }

  // A variant with stock or order history cannot be removed: the rows that
  // the failed request removed come back where they were. One removed from the
  // form while the request was in flight was not part of it, and its removal
  // is for the next save.
  function putBackRemovedVariants(sentWire: Wire) {
    const rows = pf.form.getFieldValue("variants") as FormValues["variants"];
    const present = new Set(rows.map((row) => row.id).filter(Boolean));
    for (const variant of sentWire.variants) {
      if (variant.id !== undefined) {
        present.add(variant.id);
      }
    }
    const next = [...rows];
    savedRef.current.wire.variants.forEach((variant, index) => {
      if (variant.id !== undefined && !present.has(variant.id)) {
        next.splice(Math.min(index, next.length), 0, {
          key: variant.id,
          id: variant.id,
          sku: variant.sku,
          name: variant.name,
          price_delta: formatAmount(variant.price_delta),
        });
      }
    });
    pf.form.setFieldValue("variants", next);
    pf.sync();
  }

  // A save of what the form holds now, if it holds anything new and valid.
  async function save() {
    if (conflictRef.current || goneRef.current) {
      return;
    }
    if (inFlight.current) {
      queued.current = true;
      return;
    }
    if (pf.uploading) {
      return; // the save that follows the upload takes the image with it
    }
    const current = pf.form.getFieldsValue(true) as FormValues;
    const now = toWire(costOf(current));
    if (!now) {
      return;
    }
    const body = patchBody(now, savedRef.current.wire);
    if (!body) {
      return;
    }
    inFlight.current = true;
    queued.current = false;
    setSaving(true);
    setFailedFor(undefined);
    setProblem(undefined);
    setInUse(false);
    pf.clearReported();
    const sent = now.variants.map((variant) => variant.key);
    let again = false;
    try {
      const response = await updateProduct({
        resource: "products",
        id: product.id,
        values: { version: savedRef.current.version, ...body },
        mutationMode: "pessimistic",
        invalidates: [],
        successNotification: false,
        errorNotification: session.watch,
      });
      const fresh = response.data;
      adoptIds(fresh, now);
      savedRef.current = savedOf(fresh);
      setSaved(savedRef.current);
      again = queued.current;
    } catch (error) {
      fail(error, current, now, sent);
    } finally {
      inFlight.current = false;
      queued.current = false;
      setSaving(false);
    }
    if (again && mounted.current) {
      void saveRef.current?.();
    }
  }
  useEffect(() => {
    saveRef.current = save;
  });

  // The timer: quiet for the delay, valid, something new, and not stopped.
  const waiting =
    pf.valid &&
    !pf.uploading &&
    changes !== undefined &&
    !conflict &&
    !gone &&
    signature !== failedFor;
  useEffect(() => {
    if (!waiting) {
      return;
    }
    const timer = setTimeout(() => void saveRef.current?.(), autoSaveDelayMs);
    return () => clearTimeout(timer);
  }, [waiting, signature]);

  function retry() {
    setFailedFor(undefined);
    void save();
  }

  // `Save now`: an invalid form takes the user to what is wrong instead.
  function saveNow() {
    if (!pf.valid) {
      pf.focusFirstError();
      return;
    }
    void save();
  }

  async function reloadNow() {
    setReloading(true);
    try {
      if (await reload()) {
        session.markEnded();
      }
    } finally {
      setReloading(false);
    }
  }

  const failed = failedFor !== undefined || problem !== undefined;
  const state = saving ? (
    "Saving…"
  ) : pf.uploading ? (
    "Uploading image…"
  ) : conflict || gone || failed ? (
    <>
      Could not save
      {!conflict && !gone ? (
        <>
          {" "}
          <Button type="link" size="small" onClick={retry}>
            Retry
          </Button>
        </>
      ) : null}
    </>
  ) : unsaved ? (
    "Unsaved changes"
  ) : (
    "All changes saved"
  );

  const blocked = conflict || gone;
  const stopped = blocked || pf.uploading;
  return (
    <div style={{ maxWidth: 880 }}>
      <div
        className={phone ? "backroom-edit-header" : ""}
        style={{
          display: "flex",
          flexWrap: "wrap",
          alignItems: "center",
          justifyContent: "space-between",
          gap: 12,
          marginBottom: 16,
        }}
      >
        <div>
          <Typography.Title level={2} style={{ margin: 0 }}>
            {saved.name}
          </Typography.Title>
          <Typography.Text type="secondary" role="status">
            {state}
          </Typography.Text>
        </div>
        <Button
          onClick={saveNow}
          loading={saving}
          disabled={stopped}
          className={stopped ? "backroom-two-line" : ""}
        >
          Save now
          {stopped ? (
            <Typography.Text type="secondary" className="backroom-menu-reason">
              {conflict
                ? "Reload first"
                : gone
                  ? "Product no longer exists"
                  : "Wait for the image to finish uploading"}
            </Typography.Text>
          ) : null}
        </Button>
      </div>
      {conflict ? (
        <Alert
          type="warning"
          showIcon
          message="This product was changed by someone else."
          description="Reload to see the latest version. Your unsaved changes will be lost."
          action={
            <Button
              size="small"
              type="primary"
              loading={reloading}
              onClick={() => void reloadNow()}
            >
              Reload
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {gone ? (
        <Alert
          type="error"
          showIcon
          message="This product no longer exists."
          action={<Link to={branchPath("/products")}>Back to products</Link>}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {inUse ? (
        <Alert
          type="error"
          showIcon
          closable
          message="A variant with stock or order history cannot be removed."
          onClose={() => setInUse(false)}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {problem ? (
        <Alert
          type="error"
          showIcon
          message={problem}
          closable
          onClose={() => setProblem(undefined)}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {pf.rest.length > 0 ? (
        <Alert
          type="error"
          showIcon
          message="Could not save the product."
          description={pf.rest.join(" ")}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Card>
        <Form
          form={pf.form}
          name="product-edit"
          layout="vertical"
          initialValues={initial}
          onValuesChange={() => pf.sync()}
          onFinish={saveNow}
        >
          <ProductFields
            showCost={canCost && pf.values.cost_price !== undefined}
            costLost={!canCost && pf.values.cost_price !== undefined}
            values={pf.values}
            error={pf.error}
            choices={choices}
            onImageBusyChange={pf.setUploading}
            onSessionEnded={session.markEnded}
          />
        </Form>
      </Card>
    </div>
  );
}
