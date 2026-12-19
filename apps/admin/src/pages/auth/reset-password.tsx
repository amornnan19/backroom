import { useGo, useNotification, useUpdatePassword } from "@refinedev/core";
import { Alert, Button, Form, Input, Result } from "antd";
import { useState } from "react";
import { useNavigate } from "react-router";
import { AuthCard, BackToSignIn } from "./card";
import { useLinkToken } from "./use-link-token";

type Values = { password: string; confirmPassword: string };

function Unusable({ title }: { title: string }) {
  const navigate = useNavigate();

  return (
    <AuthCard heading="Set a new password" footer={<BackToSignIn />}>
      <Result
        status="warning"
        title={title}
        extra={
          <Button type="primary" onClick={() => navigate("/forgot-password")}>
            Request a new link
          </Button>
        }
      />
    </AuthCard>
  );
}

export function ResetPasswordPage() {
  const token = useLinkToken();
  const [form] = Form.useForm<Values>();
  const [failure, setFailure] = useState<string>();
  const [tokenFailed, setTokenFailed] = useState(false);
  const go = useGo();
  const { open } = useNotification();
  // The page shows a failure itself; Refine's toast is switched off.
  const { mutateAsync: updatePassword, isPending } = useUpdatePassword({
    mutationOptions: { onSuccess: () => undefined },
  });

  if (!token) {
    return <Unusable title="This reset link is incomplete." />;
  }
  if (tokenFailed) {
    return <Unusable title="This reset link is invalid or has expired." />;
  }

  async function submit({ password }: Values) {
    setFailure(undefined);
    const result = await updatePassword({ password, token });
    if (result?.success) {
      const message = result.successNotification?.message;
      if (message) {
        open?.({ type: "success", message, key: "password-reset" });
      }
      go({ to: "/login", type: "replace" });
    } else if (result?.field === "token") {
      setTokenFailed(true);
    } else if (result?.field === "new_password") {
      form.setFields([
        { name: "password", errors: [result.error?.message ?? ""] },
      ]);
    } else {
      setFailure(
        result?.error?.message ?? "Could not change the password. Try again.",
      );
    }
  }

  return (
    <AuthCard heading="Set a new password" footer={<BackToSignIn />}>
      {failure && (
        <Alert
          type="error"
          role="alert"
          showIcon
          message={failure}
          style={{ marginBottom: 16 }}
        />
      )}
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        onFinish={submit}
      >
        <Form.Item
          name="password"
          label="New password"
          extra="At least 10 characters."
          rules={[{ required: true, message: "New password is required." }]}
        >
          <Input type="password" autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          name="confirmPassword"
          label="Confirm new password"
          dependencies={["password"]}
          rules={[
            { required: true, message: "Confirm the new password." },
            ({ getFieldValue }) => ({
              validator: (_, value) =>
                !value || getFieldValue("password") === value
                  ? Promise.resolve()
                  : Promise.reject(new Error("Passwords do not match.")),
            }),
          ]}
        >
          <Input type="password" autoComplete="new-password" />
        </Form.Item>
        <Button type="primary" htmlType="submit" block loading={isPending}>
          Change password
        </Button>
      </Form>
    </AuthCard>
  );
}
