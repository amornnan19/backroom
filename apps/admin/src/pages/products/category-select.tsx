import { Alert, Button, TreeSelect } from "antd";
import { unreachableText, isUnreachable } from "../../api/errors";
import type { CategoryChoices } from "./categories";

type Props = {
  choices: CategoryChoices;
  id?: string;
  value?: string | undefined;
  onChange?: (value: string | undefined) => void;
  placeholder?: string;
  allowClear?: boolean;
};

// A category picker over the whole tree, searchable by name. A load that
// failed says so next to the picker, with Retry.
export function CategorySelect({
  choices,
  id,
  value,
  onChange,
  placeholder = "Select a category",
  allowClear = false,
}: Props) {
  return (
    <>
      <TreeSelect<string | undefined>
        {...(id !== undefined ? { id } : {})}
        {...(onChange ? { onChange } : {})}
        style={{ width: "100%" }}
        value={value}
        loading={choices.loading}
        placeholder={placeholder}
        allowClear={allowClear}
        showSearch
        treeNodeFilterProp="title"
        // Everything is rendered, so a short tree needs no virtual list.
        virtual={false}
        treeDefaultExpandAll
        treeData={choices.options}
      />
      {choices.failure ? (
        <Alert
          type="error"
          showIcon
          style={{ marginTop: 8 }}
          message={
            isUnreachable(choices.failure)
              ? unreachableText
              : "Could not load the categories."
          }
          action={
            <Button size="small" onClick={choices.reload}>
              Retry
            </Button>
          }
        />
      ) : null}
    </>
  );
}
