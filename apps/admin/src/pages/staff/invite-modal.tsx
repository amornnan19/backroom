import { useCreate, useList } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Form,
  Input,
  Modal,
  Select,
} from "antd";
import { useState } from "react";
import { useShellBranch, branchLabel } from "../../branch";
import type { Invitation, InvitationCreate, Role } from "../../api";
import {
  failureMessage,
  isRequestError,
  rawFieldMessage,
} from "../../api/errors";
import type { RequestError } from "../../api/http";

type Values = {
  email: string;
  name: string;
  branch_id: string;
  role_id: string;
};

// What the API says about a field, in the user's words.
const fieldProblems: Record<string, Record<string, string>> = {
  email: {
    "already exists": "Someone with this email is already on the team.",
    "already invited": "This email already has an open invitation.",
  },
  role_id: {
    "grants a permission you do not hold":
      "This role grants a permission you do not hold.",
  },
};

const fields = ["email", "name", "branch_id", "role_id"] as const;

// The form that invites a person. It is mounted while the modal is open; the
// list page reloads the invitations once it has sent one.
export function InviteModal({
  open,
  onClose,
  onSent,
}: {
  open: boolean;
  onClose: () => void;
  onSent: () => void;
}) {
  const { notification } = AntdApp.useApp();
  const { branches, active } = useShellBranch();
  const [form] = Form.useForm<Values>();
  const [alert, setAlert] = useState<string>();
  const {
    mutateAsync: create,
    mutation: { isPending },
  } = useCreate<Invitation, RequestError, InvitationCreate>();
  const { query: rolesQuery, result: rolesResult } = useList<
    Role,
    RequestError
  >({
    resource: "roles",
    pagination: { pageSize: 100 },
    sorters: [{ field: "name", order: "asc" }],
    queryOptions: { enabled: open, retry: false },
    errorNotification: false,
  });

  function close() {
    if (!isPending) {
      form.resetFields();
      setAlert(undefined);
      onClose();
    }
  }

  async function submit(values: Values) {
    setAlert(undefined);
    // Every field starts clean: a field the new answer does not name has no
    // rule of its own that would clear it.
    form.setFields(fields.map((name) => ({ name, errors: [] })));
    try {
      const response = await create({
        resource: "invitations",
        values: {
          email: values.email.trim(),
          name: values.name.trim(),
          branch_id: values.branch_id,
          role_id: values.role_id,
        },
        successNotification: false,
        errorNotification: false,
      });
      notification.success({
        key: "invitation-sent",
        message: `Invitation sent to ${response.data.email}.`,
      });
      form.resetFields();
      onSent();
      onClose();
    } catch (error) {
      if (!isRequestError(error)) {
        setAlert("Could not send the invitation. Try again.");
        return;
      }
      if (error.statusCode === 401) {
        return; // ends the session
      }
      if (error.statusCode === 422) {
        const found = fields.flatMap((name) => {
          const raw = rawFieldMessage(error, name);
          return raw === undefined
            ? []
            : [
                {
                  name,
                  errors: [fieldProblems[name]?.[raw] ?? failureText(raw)],
                },
              ];
        });
        if (found.length > 0) {
          form.setFields(found);
          return;
        }
      }
      if (error.statusCode === 403 && error.message === "forbidden") {
        setAlert("You cannot invite staff to this branch.");
        return;
      }
      setAlert(
        failureMessage(error, "Could not send the invitation. Try again."),
      );
    }
  }

  const roleOptions = (rolesResult?.data ?? []).map((role) => ({
    value: role.id,
    label: role.name,
  }));

  return (
    <Modal
      open={open}
      title="Invite staff"
      onCancel={close}
      maskClosable={false}
      keyboard={!isPending}
      destroyOnHidden
      forceRender={false}
      footer={
        <>
          <Button
            className="backroom-touch"
            onClick={close}
            disabled={isPending}
          >
            Cancel
          </Button>
          <Button
            type="primary"
            className="backroom-touch"
            loading={isPending}
            onClick={() => form.submit()}
          >
            Send invitation
          </Button>
        </>
      }
    >
      {alert ? (
        <Alert
          type="error"
          role="alert"
          showIcon
          message={alert}
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        noValidate
        initialValues={{ branch_id: active?.id }}
        onFinish={(values) => void submit(values)}
      >
        <Form.Item
          name="email"
          label="Email"
          rules={[
            { required: true, whitespace: true, message: "Email is required." },
          ]}
        >
          <Input autoComplete="off" inputMode="email" />
        </Form.Item>
        <Form.Item
          name="name"
          label="Name"
          rules={[
            { required: true, whitespace: true, message: "Name is required." },
          ]}
        >
          <Input autoComplete="off" maxLength={100} />
        </Form.Item>
        <Form.Item
          name="branch_id"
          label="Branch"
          rules={[{ required: true, message: "Choose a branch." }]}
        >
          <Select
            options={branches.map((branch) => ({
              value: branch.id,
              label: branchLabel(branch),
            }))}
          />
        </Form.Item>
        <Form.Item
          name="role_id"
          label="Role"
          rules={[{ required: true, message: "Choose a role." }]}
          extra={
            rolesQuery.isError ? (
              <Alert
                type="error"
                showIcon
                message="Could not load the roles."
                action={
                  <Button
                    className="backroom-touch"
                    onClick={() => void rolesQuery.refetch()}
                  >
                    Retry
                  </Button>
                }
              />
            ) : undefined
          }
        >
          <Select options={roleOptions} loading={rolesQuery.isLoading} />
        </Form.Item>
      </Form>
    </Modal>
  );
}

function failureText(raw: string): string {
  const text = raw.charAt(0).toUpperCase() + raw.slice(1);
  return /[.!?]$/.test(text) ? text : `${text}.`;
}
