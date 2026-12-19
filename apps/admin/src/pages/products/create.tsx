import { useCreate, useWarnAboutChange } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Form,
  Space,
  Typography,
} from "antd";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import type { Product, ProductCreate } from "../../api";
import { failureMessage, isRequestError } from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useAccess } from "../../access";
import { useBranchPath } from "../../branch";
import { useCategoryChoices } from "./categories";
import { ProductFields } from "./fields";
import { useLeaveGuard, useSessionEnded } from "./guard";
import { emptyValues, toWire, variantInputs } from "./model";
import { useProductForm } from "./use-product-form";

const createdKey = "product-create";

export function ProductCreatePage() {
  const { notification } = AntdApp.useApp();
  const navigate = useNavigate();
  const branchPath = useBranchPath();
  const { warnWhen } = useWarnAboutChange();
  // The session ended (a 401): see `useSessionEnded`.
  const session = useSessionEnded();
  const { mutateAsync: createProduct } = useCreate<
    Product,
    RequestError,
    ProductCreate
  >();
  const choices = useCategoryChoices();
  const { can } = useAccess();
  const canCost = can("products", "view_cost");
  const [initial] = useState(() => emptyValues(canCost));
  const pf = useProductForm(initial, "create", canCost);
  const [saving, setSaving] = useState(false);
  const [problem, setProblem] = useState<string>();
  // The id of the product once it has been created.
  const [created, setCreated] = useState<string>();

  const dirty =
    pf.uploading || JSON.stringify(pf.values) !== JSON.stringify(initial);
  useLeaveGuard(dirty && created === undefined && !session.ended);

  // The way to the new product's page is taken once the guard is down: a
  // navigation made in the same breath as the last save would still meet it.
  useEffect(() => {
    if (created !== undefined && !warnWhen) {
      navigate(branchPath(`/products/${created}/edit`), { replace: true });
    }
  }, [created, warnWhen, navigate, branchPath]);

  async function submit() {
    // The button is disabled meanwhile; Enter in a field could still submit.
    if (pf.uploading) {
      return;
    }
    const current = pf.sync();
    // Without the permission the key is never sent, whatever the form holds.
    const wire = toWire(
      canCost ? current : { ...current, cost_price: undefined },
    );
    if (!wire) {
      pf.attempt();
      pf.focusFirstError();
      return;
    }
    setSaving(true);
    setProblem(undefined);
    pf.clearReported();
    try {
      const response = await createProduct({
        resource: "products",
        values: {
          sku: wire.sku,
          name: wire.name,
          category_id: wire.category_id,
          status: wire.status,
          price: wire.price,
          ...(wire.cost_price !== undefined
            ? { cost_price: wire.cost_price }
            : {}),
          ...(wire.image_upload_id !== null
            ? { image_upload_id: wire.image_upload_id }
            : {}),
          variants: variantInputs(wire.variants),
        },
        invalidates: [],
        successNotification: false,
        errorNotification: session.watch,
      });
      notification.success({
        key: createdKey,
        message: "Product created.",
      });
      setCreated(String(response.data.id));
    } catch (error) {
      const failure: RequestError = isRequestError(error)
        ? error
        : { statusCode: 0, message: "Network error" };
      // A 401 was handed to Refine's `onError`: the session ends.
      if (failure.statusCode === 401) {
        session.markEnded();
        return;
      }
      if (
        failure.statusCode === 422 &&
        pf.report(
          failure,
          current,
          wire.variants.map((variant) => variant.key),
        )
      ) {
        pf.focusFirstError();
        return;
      }
      setProblem(
        failureMessage(failure, "Could not create the product. Try again."),
      );
    } finally {
      setSaving(false);
    }
  }

  return (
    <div style={{ maxWidth: 880 }}>
      <Typography.Title level={2}>New product</Typography.Title>
      {problem ? (
        <Alert
          type="error"
          showIcon
          closable
          message={problem}
          onClose={() => setProblem(undefined)}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      {pf.rest.length > 0 ? (
        <Alert
          type="error"
          showIcon
          message="Could not create the product."
          description={pf.rest.join(" ")}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Card>
        <Form
          form={pf.form}
          name="product-create"
          layout="vertical"
          initialValues={initial}
          onValuesChange={() => pf.sync()}
          onFinish={() => void submit()}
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
          <div style={{ marginTop: 24 }}>
            <Space>
              <Button onClick={() => navigate(branchPath("/products"))}>
                Cancel
              </Button>
              <Button
                type="primary"
                htmlType="submit"
                loading={saving}
                disabled={pf.uploading}
                className={pf.uploading ? "backroom-two-line" : ""}
              >
                Create product
                {pf.uploading ? (
                  <Typography.Text
                    type="secondary"
                    className="backroom-menu-reason"
                  >
                    Wait for the image to finish uploading
                  </Typography.Text>
                ) : null}
              </Button>
            </Space>
          </div>
        </Form>
      </Card>
    </div>
  );
}
