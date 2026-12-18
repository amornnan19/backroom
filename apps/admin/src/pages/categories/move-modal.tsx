import { Alert, Button, Form, Modal, TreeSelect } from "antd";
import { useState } from "react";
import type { CategoryNode } from "../../api";
import {
  depthOf,
  heightOf,
  indexTree,
  maxDepth,
  refusal,
  type Index,
} from "./tree";

// `Move to…`: pick the new parent of one category. The parents that would
// break a rule are shown but cannot be picked: the category itself, what is
// under it, and a parent that would push the category (with everything under
// it) below the fourth level.

const top = "top";

type Option = {
  value: string;
  title: string;
  disabled?: boolean;
  children?: Option[];
};

function options(
  nodes: CategoryNode[],
  index: Index,
  moving: string,
): Option[] {
  return nodes.map((node) => ({
    value: node.id,
    title: node.name,
    disabled: refusal(index, moving, node.id) !== undefined,
    children: options(node.children, index, moving),
  }));
}

const nothingUnder =
  "This category and its subcategories are already 4 levels deep, so it can only be at the top level.";
const nothingAtAll =
  "This category and its subcategories are already 4 levels deep, so it cannot be moved under another category.";

// Every parent, flattened.
function allOf(nodes: CategoryNode[]): CategoryNode[] {
  return nodes.flatMap((node) => [node, ...allOf(node.children)]);
}

type Props = {
  roots: CategoryNode[];
  node: CategoryNode;
  // Where it is now (null: the top level).
  parent: string | null;
  // Resolves when the move has settled; the dialog stays open, with Move
  // loading, until then.
  onSubmit: (parent: string | null) => Promise<void>;
  // Another change is in flight: Move waits for it.
  pending?: boolean;
  // The dialog has finished closing (its animation is over).
  onClosed: () => void;
};

export function MoveModal({
  roots,
  node,
  parent,
  onSubmit,
  pending = false,
  onClosed,
}: Props) {
  const [open, setOpen] = useState(true);
  // Where it was when the dialog opened: the tree behind it changes as soon as
  // Move is pressed.
  const [from] = useState(parent);
  const initial = from ?? top;
  const [value, setValue] = useState<string>(initial);
  const [sent, setSent] = useState(false);
  const index = indexTree(roots);

  // Nowhere to put it but the top level: no parent other than the current one
  // would take it, and it (with what is above and under it) fills the four
  // levels. Said in the dialog, because a list of greyed-out options does not
  // say why.
  const elsewhere = allOf(roots).some(
    (candidate) =>
      candidate.id !== from &&
      refusal(index, node.id, candidate.id) === undefined,
  );
  const full =
    depthOf(index, node.id) + heightOf(node) - 1 >= maxDepth && !elsewhere;

  async function submit() {
    if (sent || pending) {
      return;
    }
    setSent(true);
    try {
      await onSubmit(value === top ? null : value);
    } finally {
      setOpen(false);
    }
  }

  return (
    <Modal
      title={`Move “${node.name}”`}
      open={open}
      onCancel={() => setOpen(false)}
      afterClose={onClosed}
      footer={
        <>
          <Button onClick={() => setOpen(false)}>Cancel</Button>
          <Button
            type="primary"
            disabled={value === initial}
            loading={sent || pending}
            onClick={() => void submit()}
          >
            Move
          </Button>
        </>
      }
    >
      {full ? (
        <Alert
          type="info"
          showIcon
          message={from === null ? nothingAtAll : nothingUnder}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Form layout="vertical" requiredMark={false}>
        <Form.Item label="New parent" htmlFor="category-new-parent">
          <TreeSelect<string>
            id="category-new-parent"
            style={{ width: "100%" }}
            value={value}
            onChange={setValue}
            // Everything is rendered, so a short tree needs no virtual list.
            virtual={false}
            treeDefaultExpandAll
            treeData={[
              { value: top, title: "Top level" },
              ...options(roots, index, node.id),
            ]}
          />
        </Form.Item>
      </Form>
    </Modal>
  );
}
