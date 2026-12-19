import { Button, Modal } from "antd";
import { useRef, type ReactNode } from "react";

// A question before something that is hard to take back. `Cancel` has focus,
// so Enter does not do it by accident. While the request is on its way both
// buttons are disabled and the dialog stays.
export function Confirm({
  open,
  title,
  description,
  action,
  busy,
  onConfirm,
  onCancel,
}: {
  open: boolean;
  title: string;
  description: ReactNode;
  action: string;
  busy: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}) {
  const cancel = useRef<HTMLButtonElement>(null);
  return (
    <Modal
      open={open}
      afterOpenChange={(opened) => {
        if (opened) {
          cancel.current?.focus();
        }
      }}
      title={title}
      closable={false}
      maskClosable={false}
      keyboard={!busy}
      destroyOnHidden
      onCancel={onCancel}
      footer={
        <>
          <Button
            ref={cancel}
            className="backroom-touch"
            disabled={busy}
            onClick={onCancel}
          >
            Cancel
          </Button>
          <Button
            type="primary"
            danger
            className="backroom-touch"
            loading={busy}
            onClick={onConfirm}
          >
            {action}
          </Button>
        </>
      }
    >
      {description}
    </Modal>
  );
}
