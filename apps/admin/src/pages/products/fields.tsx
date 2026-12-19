import {
  Alert,
  Button,
  Form,
  Input,
  Select,
  Typography,
  type InputProps,
} from "antd";
import { useAccess } from "../../access";
import { Icon, deletePath, plusPath } from "../../icons";
import type { CategoryChoices } from "./categories";
import {
  maxVariants,
  messages,
  newVariant,
  sellsForText,
  statuses,
  type FormValues,
} from "./model";
import { CategorySelect } from "./category-select";
import { ImageField, imageMessages } from "./image-field";

// The fields of the product form, shared by the create and the edit page. The
// page owns the `Form` and the values; the errors come from the page too
// (`error`), so each field shows what `validate` and the API said about it.

type Props = {
  // The cost price field and its hint: absent for a user without
  // `products:view_cost`.
  showCost: boolean;
  // The cost price was lost while the form was open (the permission went):
  // said once, where the field was.
  costLost?: boolean;
  values: FormValues;
  error: (path: string) => string | undefined;
  choices: CategoryChoices;
  // The image field tells the page when a file is on its way, and when the
  // session ended under an upload.
  onImageBusyChange: (busy: boolean) => void;
  onSessionEnded: () => void;
};

// A text input that upper-cases what is typed, keeping the caret where it was:
// setting the value on the element first means React finds nothing to change,
// and does not move the caret to the end.
function SkuInput({ onChange, ...rest }: InputProps) {
  return (
    <Input
      {...rest}
      autoComplete="off"
      autoCapitalize="characters"
      spellCheck={false}
      onChange={(event) => {
        const field = event.target;
        const upper = field.value.toUpperCase();
        if (upper !== field.value) {
          const { selectionStart, selectionEnd } = field;
          field.value = upper;
          field.setSelectionRange(selectionStart, selectionEnd);
        }
        onChange?.(event);
      }}
    />
  );
}

export function ProductFields({
  showCost,
  costLost = false,
  values,
  error,
  choices,
  onImageBusyChange,
  onSessionEnded,
}: Props) {
  const rows = values.variants.length;
  // The hint is for someone who can upload; without it the field is read-only.
  const canUpload = useAccess().can("uploads", "create");
  // Tells a screen reader which field the message is about.
  const invalid = (path: string) =>
    error(path) ? { "aria-invalid": true } : {};
  // The props that put a message under a field.
  const status = (path: string) => {
    const message = error(path);
    return message ? { validateStatus: "error" as const, help: message } : {};
  };

  return (
    <>
      <Typography.Title level={4}>Details</Typography.Title>
      <Form.Item
        label="Image"
        name="image"
        extra={canUpload ? imageMessages.hint : undefined}
      >
        <ImageField
          message={error("image")}
          onBusyChange={onImageBusyChange}
          onSessionEnded={onSessionEnded}
        />
      </Form.Item>
      <Form.Item label="Name" name="name" required {...status("name")}>
        <Input autoComplete="off" {...invalid("name")} />
      </Form.Item>
      <Form.Item
        label="SKU"
        name="sku"
        required
        extra="Letters, digits and hyphens."
        {...status("sku")}
      >
        <SkuInput {...invalid("sku")} />
      </Form.Item>
      <Form.Item
        label="Category"
        name="category_id"
        required
        {...status("category_id")}
      >
        <CategorySelect choices={choices} />
      </Form.Item>
      <Form.Item label="Status" name="status">
        <Select options={statuses} />
      </Form.Item>

      <Typography.Title level={4}>Pricing</Typography.Title>
      <Form.Item label="Price" name="price" required {...status("price")}>
        <Input
          {...invalid("price")}
          prefix="฿"
          inputMode="decimal"
          autoComplete="off"
          placeholder="0.00"
        />
      </Form.Item>
      {showCost ? (
        <Form.Item
          label="Cost price"
          name="cost_price"
          required
          extra="Only visible to staff with permission."
          {...status("cost_price")}
        >
          <Input
            {...invalid("cost_price")}
            prefix="฿"
            inputMode="decimal"
            autoComplete="off"
            placeholder="0.00"
          />
        </Form.Item>
      ) : costLost ? (
        <Alert
          type="info"
          message="You can no longer see or change the cost price; it was left out."
          style={{ marginBottom: 24 }}
        />
      ) : null}

      <Typography.Title level={4}>Variants</Typography.Title>
      <Typography.Paragraph type="secondary">
        Added to the product price. Use a negative amount for a cheaper variant.
      </Typography.Paragraph>
      <Form.List name="variants">
        {(fields, { add, remove }) => (
          <>
            {fields.map((field, index) => {
              const row = values.variants[index];
              if (!row) {
                return null;
              }
              const at = (name: string) => `variants.${row.key}.${name}`;
              const n = index + 1;
              return (
                <div
                  className="backroom-variant"
                  key={field.key}
                  role="group"
                  aria-label={`Variant ${n}`}
                >
                  <Form.Item
                    label="SKU"
                    name={[field.name, "sku"]}
                    required
                    {...status(at("sku"))}
                  >
                    <SkuInput
                      aria-label={`Variant ${n} SKU`}
                      {...invalid(at("sku"))}
                    />
                  </Form.Item>
                  <Form.Item
                    label="Name"
                    name={[field.name, "name"]}
                    required
                    {...status(at("name"))}
                  >
                    <Input
                      autoComplete="off"
                      aria-label={`Variant ${n} name`}
                      {...invalid(at("name"))}
                    />
                  </Form.Item>
                  <Form.Item
                    label="Price difference"
                    name={[field.name, "price_delta"]}
                    {...status(at("price_delta"))}
                  >
                    <Input
                      prefix="฿"
                      inputMode="decimal"
                      autoComplete="off"
                      aria-label={`Variant ${n} price difference`}
                      {...invalid(at("price_delta"))}
                    />
                  </Form.Item>
                  <Form.Item label="Sells for">
                    <span
                      className="backroom-sells-for"
                      aria-label={`Variant ${n} sells for`}
                    >
                      {sellsForText(values.price, row.price_delta)}
                    </span>
                  </Form.Item>
                  <Button
                    className="backroom-variant-remove backroom-touch"
                    aria-label={`Remove variant ${n}`}
                    icon={<Icon path={deletePath} outline />}
                    disabled={rows === 1}
                    onClick={() => remove(field.name)}
                  />
                </div>
              );
            })}
            {rows === 1 ? (
              <Typography.Paragraph type="secondary">
                {messages.needVariant}
              </Typography.Paragraph>
            ) : null}
            {error("variants") ? (
              <Alert type="error" showIcon message={error("variants")} />
            ) : null}
            <Button
              icon={<Icon path={plusPath} />}
              disabled={rows >= maxVariants}
              onClick={() => add(newVariant())}
            >
              Add variant
            </Button>
            {rows >= maxVariants ? (
              <Typography.Paragraph type="secondary" style={{ marginTop: 8 }}>
                A product can have at most {maxVariants} variants.
              </Typography.Paragraph>
            ) : null}
          </>
        )}
      </Form.List>
    </>
  );
}
