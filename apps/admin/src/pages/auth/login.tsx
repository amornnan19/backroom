import {
  useGo,
  useInvalidateAuthStore,
  useLogin,
  useParsed,
} from "@refinedev/core";
import { Alert, Button, Form, Input, type InputRef } from "antd";
import { useRef, useState } from "react";
import { Link, Navigate, useLocation } from "react-router";
import { readTo } from "../../providers/auth-provider";
import { AuthCard } from "./card";

type Values = { email: string; password: string };

export function LoginPage() {
  const { params } = useParsed();
  const { search } = useLocation();
  const to = readTo(params?.to, search);
  const reason = new URLSearchParams(search).get("reason");
  const expired = reason === "expired";
  const invited = reason === "invited";

  const [form] = Form.useForm<Values>();
  const passwordRef = useRef<InputRef>(null);
  const [failure, setFailure] = useState<string>();
  const go = useGo();
  const invalidateAuthStore = useInvalidateAuthStore();
  // Refine's own handler would raise a toast for a failure and invalidate the
  // session check, which reloads the page; the page shows the failure itself.
  const { mutateAsync: login, isPending } = useLogin({
    mutationOptions: {
      onSuccess: async ({ success, redirectTo }) => {
        if (success) {
          await invalidateAuthStore();
          go({ to: to.path ?? redirectTo ?? "/", type: "replace" });
        }
      },
    },
  });

  // `to` is followed as it is, so one that is not a plain path is dropped
  // before the form can be submitted.
  if (!to.valid) {
    return <Navigate to="/login" replace />;
  }

  async function submit(values: Values) {
    setFailure(undefined);
    const result = await login({ ...values, to: to.path });
    if (!result.success) {
      setFailure(result.error?.message ?? "Could not sign in. Try again.");
      form.setFieldValue("password", "");
      passwordRef.current?.focus();
    }
  }

  return (
    <AuthCard heading="Sign in">
      {expired && (
        <Alert
          type="info"
          showIcon
          message="Your session has ended. Sign in again."
          style={{ marginBottom: 16 }}
        />
      )}
      {invited && (
        <Alert
          type="success"
          role="status"
          showIcon
          message="Your account is ready. Sign in."
          style={{ marginBottom: 16 }}
        />
      )}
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
          name="email"
          label="Email"
          rules={[{ required: true, message: "Email is required." }]}
        >
          <Input type="email" autoComplete="username" />
        </Form.Item>
        <Form.Item
          name="password"
          label="Password"
          rules={[{ required: true, message: "Password is required." }]}
          style={{ marginBottom: 8 }}
        >
          <Input
            type="password"
            autoComplete="current-password"
            ref={passwordRef}
          />
        </Form.Item>
        <Link className="backroom-auth-link" to="/forgot-password">
          Forgot password?
        </Link>
        <Button
          type="primary"
          htmlType="submit"
          block
          loading={isPending}
          style={{ marginTop: 16 }}
        >
          Sign in
        </Button>
      </Form>
    </AuthCard>
  );
}
