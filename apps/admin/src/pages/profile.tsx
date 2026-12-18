import { useGetIdentity, useNotification, useOnError } from "@refinedev/core";
import { Button, Card, Form, Input, Select, Space, Typography } from "antd";
import { useState } from "react";
import { changePassword } from "../api/auth";
import {
  fieldMessage,
  isRequestError,
  sentence,
  tooManyAttempts,
} from "../api/errors";
import type { RequestError } from "../api/http";
import type { Me, UpdateMeRequest } from "../api";
import { authProvider } from "../providers/auth-provider";

type ProfileValues = Required<UpdateMeRequest>;
type PasswordValues = { current_password: string; new_password: string };

const locales = [
  { label: "ไทย", value: "th" },
  { label: "English", value: "en" },
];

// Shows a failed request. A 401 signs the user out through Refine's `onError`
// path; a 403 shows the API's message and keeps the session.
function useReportFailure() {
  const { open } = useNotification();
  const { mutate: checkError } = useOnError();

  return (error: unknown, fallback: string) => {
    const failure: RequestError = isRequestError(error)
      ? error
      : { statusCode: 0, message: "Network error" };
    checkError(failure);
    if (failure.statusCode === 401) {
      return;
    }
    let message = fallback;
    if (failure.statusCode === 403) {
      message = sentence(failure.message);
    } else if (failure.statusCode === 429) {
      message = tooManyAttempts(failure.retryAfter);
    } else if (failure.statusCode === 503) {
      message = "The server is busy. Try again in a moment.";
    } else if (failure.statusCode === 0) {
      message = "Cannot reach the server. Check your connection.";
    }
    open?.({ type: "error", message, key: "profile-error" });
  };
}

function ProfileCard({ me, refresh }: { me: Me; refresh: () => void }) {
  const [form] = Form.useForm<ProfileValues>();
  const [saving, setSaving] = useState(false);
  const { open } = useNotification();
  const reportFailure = useReportFailure();

  async function save(values: ProfileValues) {
    setSaving(true);
    try {
      await authProvider.updateIdentity({
        name: values.name.trim(),
        locale: values.locale,
      });
      refresh();
      open?.({ type: "success", message: "Profile saved.", key: "profile" });
    } catch (error) {
      const fieldErrors = isRequestError(error)
        ? (["name", "locale"] as const).flatMap((name) => {
            const message = fieldMessage(error, name);
            return message ? [{ name, errors: [message] }] : [];
          })
        : [];
      if (fieldErrors.length > 0) {
        form.setFields(fieldErrors);
      } else {
        reportFailure(error, "Could not save the profile. Try again.");
      }
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card title="Details">
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{ name: me.name, locale: me.locale }}
        onFinish={save}
      >
        <Form.Item
          name="name"
          label="Name"
          rules={[
            { required: true, whitespace: true, message: "Name is required." },
            { max: 100, message: "Name must be at most 100 characters." },
          ]}
        >
          <Input autoComplete="name" />
        </Form.Item>
        <Form.Item name="locale" label="Language">
          <Select options={locales} />
        </Form.Item>
        <Button type="primary" htmlType="submit" loading={saving}>
          Save
        </Button>
      </Form>
    </Card>
  );
}

function PasswordCard() {
  const [form] = Form.useForm<PasswordValues>();
  const [saving, setSaving] = useState(false);
  const { open } = useNotification();
  const reportFailure = useReportFailure();

  async function save(values: PasswordValues) {
    setSaving(true);
    try {
      await changePassword(values);
      form.resetFields();
      open?.({
        type: "success",
        message: "Password changed. Other devices have been signed out.",
        key: "password",
      });
    } catch (error) {
      if (isRequestError(error) && error.statusCode === 422) {
        const wrong = Boolean(error.errors?.current_password);
        const weak = fieldMessage(error, "new_password");
        if (wrong || weak) {
          if (wrong) {
            form.setFields([
              {
                name: "current_password",
                errors: ["Current password is incorrect."],
              },
            ]);
          }
          if (weak) {
            form.setFields([{ name: "new_password", errors: [weak] }]);
          }
          return;
        }
      }
      reportFailure(error, "Could not change the password. Try again.");
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card title="Password">
      <Form form={form} layout="vertical" requiredMark={false} onFinish={save}>
        <Form.Item
          name="current_password"
          label="Current password"
          rules={[{ required: true, message: "Current password is required." }]}
        >
          <Input type="password" autoComplete="current-password" />
        </Form.Item>
        <Form.Item
          name="new_password"
          label="New password"
          extra="At least 10 characters."
          rules={[{ required: true, message: "New password is required." }]}
        >
          <Input type="password" autoComplete="new-password" />
        </Form.Item>
        <Button type="primary" htmlType="submit" loading={saving}>
          Change password
        </Button>
      </Form>
    </Card>
  );
}

export function ProfilePage() {
  const { data: me, refetch } = useGetIdentity<Me>();

  return (
    <div>
      <Typography.Title level={2}>Profile</Typography.Title>
      <Space
        direction="vertical"
        size="large"
        style={{ width: "100%", maxWidth: 560 }}
      >
        {me ? (
          <ProfileCard me={me} refresh={() => void refetch()} />
        ) : (
          <Card loading />
        )}
        <PasswordCard />
      </Space>
    </div>
  );
}
