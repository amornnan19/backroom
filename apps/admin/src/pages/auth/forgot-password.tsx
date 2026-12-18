import { useForgotPassword } from "@refinedev/core";
import { Alert, Button, Form, Input, Result, Typography } from "antd";
import { useState } from "react";
import { Link } from "react-router";
import { AuthCard, BackToSignIn } from "./card";

export function ForgotPasswordPage() {
  const [sent, setSent] = useState(false);
  const [failure, setFailure] = useState<string>();
  // The page shows the result itself, so Refine's toast is switched off.
  const { mutateAsync: forgotPassword, isPending } = useForgotPassword({
    mutationOptions: { onSuccess: () => undefined },
  });

  async function submit(values: { email: string }) {
    setFailure(undefined);
    const result = await forgotPassword(values);
    if (result.success) {
      setSent(true);
    } else {
      setFailure(
        result.error?.message ?? "Could not send the reset link. Try again.",
      );
    }
  }

  if (sent) {
    return (
      <AuthCard heading="Reset your password">
        <Result
          status="success"
          title="Check your email"
          subTitle="If that address has an account, a reset link is on its way."
          extra={
            <Link className="backroom-auth-link" to="/login">
              Back to sign in
            </Link>
          }
        />
      </AuthCard>
    );
  }

  return (
    <AuthCard heading="Reset your password" footer={<BackToSignIn />}>
      <Typography.Paragraph>
        Enter your email and we will send you a reset link.
      </Typography.Paragraph>
      {failure && (
        <Alert
          type="error"
          role="alert"
          showIcon
          message={failure}
          style={{ marginBottom: 16 }}
        />
      )}
      <Form layout="vertical" requiredMark={false} onFinish={submit}>
        <Form.Item
          name="email"
          label="Email"
          rules={[{ required: true, message: "Email is required." }]}
        >
          <Input type="email" autoComplete="username" />
        </Form.Item>
        <Button type="primary" htmlType="submit" block loading={isPending}>
          Send reset link
        </Button>
      </Form>
    </AuthCard>
  );
}
