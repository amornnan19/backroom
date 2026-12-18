import { Button, Form, Input, Select, Space } from "antd";
import { useState } from "react";
import { formatAmount, toSatang } from "../../money";
import type { CategoryChoices } from "./categories";
import { CategorySelect } from "./category-select";
import type { ListFilters } from "./filters";
import { messages, statuses } from "./model";

type Props = {
  applied: ListFilters;
  choices: CategoryChoices;
  // The filters the user chose. The search text is not the panel's: it is
  // passed through as it was.
  onApply: (next: ListFilters) => void;
  onClearAll: () => void;
};

const noRange = "Price from cannot be more than Price to.";

// The fields of the `Filters` panel. It is mounted when the panel opens, so it
// starts from what is applied, and nothing is applied until `Apply`.
export function FilterPanel({ applied, choices, onApply, onClearAll }: Props) {
  const [status, setStatus] = useState(applied.status);
  const [category, setCategory] = useState(applied.category);
  const [from, setFrom] = useState(
    applied.priceFrom === undefined ? "" : formatAmount(applied.priceFrom),
  );
  const [to, setTo] = useState(
    applied.priceTo === undefined ? "" : formatAmount(applied.priceTo),
  );
  const [tried, setTried] = useState(false);

  const fromSatang = from.trim() === "" ? undefined : toSatang(from);
  const toSatangValue = to.trim() === "" ? undefined : toSatang(to);
  const fromError =
    from.trim() !== "" && fromSatang === undefined
      ? messages.amount
      : undefined;
  const toError =
    to.trim() !== "" && toSatangValue === undefined
      ? messages.amount
      : undefined;
  const rangeError =
    fromSatang !== undefined &&
    toSatangValue !== undefined &&
    fromSatang > toSatangValue
      ? noRange
      : undefined;
  const invalid =
    fromError !== undefined ||
    toError !== undefined ||
    rangeError !== undefined;

  function apply() {
    if (invalid) {
      setTried(true);
      return;
    }
    onApply({
      ...applied,
      status,
      category,
      priceFrom: fromSatang,
      priceTo: toSatangValue,
    });
  }

  return (
    <Form
      layout="vertical"
      requiredMark={false}
      style={{ width: "100%", minWidth: 0 }}
      onFinish={apply}
    >
      <Form.Item label="Status" htmlFor="filter-status">
        <Select<string[]>
          id="filter-status"
          mode="multiple"
          allowClear
          placeholder="Any status"
          options={statuses}
          value={status}
          onChange={(value) => setStatus(value as ListFilters["status"])}
        />
      </Form.Item>
      <Form.Item label="Category" htmlFor="filter-category">
        <CategorySelect
          id="filter-category"
          choices={choices}
          value={category}
          onChange={setCategory}
          placeholder="Any category"
          allowClear
        />
      </Form.Item>
      <Space align="start" style={{ display: "flex" }}>
        <Form.Item
          label="Price from"
          htmlFor="filter-price-from"
          style={{ flex: 1 }}
          {...(tried && (fromError ?? rangeError)
            ? {
                validateStatus: "error" as const,
                help: fromError ?? rangeError,
              }
            : {})}
        >
          <Input
            id="filter-price-from"
            prefix="฿"
            inputMode="decimal"
            autoComplete="off"
            placeholder="0.00"
            value={from}
            onChange={(event) => setFrom(event.target.value)}
          />
        </Form.Item>
        <Form.Item
          label="Price to"
          htmlFor="filter-price-to"
          style={{ flex: 1 }}
          {...(tried && toError
            ? { validateStatus: "error" as const, help: toError }
            : {})}
        >
          <Input
            id="filter-price-to"
            prefix="฿"
            inputMode="decimal"
            autoComplete="off"
            placeholder="0.00"
            value={to}
            onChange={(event) => setTo(event.target.value)}
          />
        </Form.Item>
      </Space>
      <Space>
        <Button type="primary" htmlType="submit">
          Apply
        </Button>
        <Button onClick={onClearAll}>Clear all</Button>
      </Space>
    </Form>
  );
}
