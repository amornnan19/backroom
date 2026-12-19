import { useGetIdentity, useIsAuthenticated, useLogout } from "@refinedev/core";
import { Alert, Button, Form, Input, Spin, Typography } from "antd";
import { useEffect, useState } from "react";
import { useNavigate } from "react-router";
import type { InvitationLookup, Me } from "../../api";
import * as authApi from "../../api/auth";
import { failureMessage, fieldMessage, isRequestError } from "../../api/errors";
import type { RequestError } from "../../api/http";
import { AuthCard, BackToSignIn } from "./card";
import { useLinkToken } from "./use-link-token";

type Values = { name: string; password: string; confirmPassword: string };

type Phase =
  | { kind: "checking" }
  | { kind: "ready"; invitation: InvitationLookup }
  | { kind: "invalid" }
  | { kind: "failed"; message: string };

const invalidText =
  "This invitation link is not valid or has expired. Ask the person who invited you for a new one. If you already created your account, sign in.";

function asRequestError(error: unknown): RequestError {
  return isRequestError(error)
    ? error
    : { statusCode: 0, message: "Network error" };
}

function Invalid() {
  return (
    <AuthCard heading="Accept your invitation" footer={<BackToSignIn />}>
      <Alert type="error" role="alert" showIcon message={invalidText} />
    </AuthCard>
  );
}

// `/accept-invitation?token=…`: the only way an account is made. The token is
// read from the address into memory (which then drops it, see `useLinkToken`)
// and sent in the body of the two calls below, and nowhere else: not in another
// address, not in storage.
export function AcceptInvitationPage() {
  const token = useLinkToken();
  const navigate = useNavigate();
  const { data: session, isLoading } = useIsAuthenticated();
  const signedIn = session?.authenticated === true;
  const { data: me } = useGetIdentity<Me>({
    queryOptions: { enabled: signedIn },
  });
  const { mutate: logout, isPending: signingOut } = useLogout();
  const [phase, setPhase] = useState<Phase>({ kind: "checking" });
  const [attempt, setAttempt] = useState(0);

  const lookingUp = token !== "" && !isLoading && !signedIn;
  useEffect(() => {
    if (!lookingUp) {
      return;
    }
    let current = true;
    authApi
      .lookupInvitation(token)
      .then(({ data }) => {
        if (current) {
          setPhase({ kind: "ready", invitation: data });
        }
      })
      .catch((error: unknown) => {
        if (!current) {
          return;
        }
        const failure = asRequestError(error);
        setPhase(
          failure.statusCode === 404 || failure.statusCode === 422
            ? { kind: "invalid" }
            : {
                kind: "failed",
                message: failureMessage(
                  failure,
                  "Could not check this invitation. Try again.",
                ),
              },
        );
      });
    return () => {
      current = false;
    };
  }, [lookingUp, token, attempt]);

  if (isLoading) {
    return (
      <AuthCard heading="Accept your invitation">
        <Spin />
      </AuthCard>
    );
  }
  if (signedIn) {
    return (
      <AuthCard heading="Accept your invitation">
        <Alert
          type="info"
          showIcon
          message={`You are signed in as ${me?.name || me?.email || "another account"}. Sign out to accept this invitation.`}
          style={{ marginBottom: 16 }}
        />
        <Button
          type="primary"
          block
          className="backroom-touch"
          loading={signingOut}
          onClick={() => logout({ redirectPath: false })}
        >
          Sign out
        </Button>
      </AuthCard>
    );
  }
  if (token === "" || phase.kind === "invalid") {
    return <Invalid />;
  }
  if (phase.kind === "failed") {
    return (
      <AuthCard heading="Accept your invitation" footer={<BackToSignIn />}>
        <Alert
          type="error"
          role="alert"
          showIcon
          message={phase.message}
          action={
            <Button
              className="backroom-touch"
              onClick={() => {
                setPhase({ kind: "checking" });
                setAttempt((n) => n + 1);
              }}
            >
              Retry
            </Button>
          }
        />
      </AuthCard>
    );
  }
  if (phase.kind === "checking") {
    return (
      <AuthCard heading="Accept your invitation">
        <div role="status" aria-label="Checking the invitation">
          <Spin />
        </div>
      </AuthCard>
    );
  }
  return (
    <Accept
      token={token}
      invitation={phase.invitation}
      onInvalid={() => setPhase({ kind: "invalid" })}
      onDone={() => navigate("/login?reason=invited", { replace: true })}
    />
  );
}

function Accept({
  token,
  invitation,
  onInvalid,
  onDone,
}: {
  token: string;
  invitation: InvitationLookup;
  onInvalid: () => void;
  onDone: () => void;
}) {
  const [form] = Form.useForm<Values>();
  const [failure, setFailure] = useState<string>();
  const [sending, setSending] = useState(false);

  async function submit(values: Values) {
    setFailure(undefined);
    // Every field starts clean: Ant Design never re-validates a field that has
    // no rule of its own.
    form.setFields(
      (["name", "password"] as const).map((name) => ({ name, errors: [] })),
    );
    setSending(true);
    try {
      await authApi.acceptInvitation({
        token,
        password: values.password,
        name: values.name.trim(),
      });
      onDone();
    } catch (error) {
      const problem = asRequestError(error);
      if (problem.statusCode === 404 || problem.statusCode === 409) {
        onInvalid();
      } else if (problem.statusCode === 422 && problem.errors?.["token"]) {
        onInvalid();
      } else if (
        problem.statusCode === 422 &&
        (fieldMessage(problem, "password") || fieldMessage(problem, "name"))
      ) {
        form.setFields(
          (["password", "name"] as const).flatMap((name) => {
            const message = fieldMessage(problem, name);
            return message ? [{ name, errors: [message] }] : [];
          }),
        );
      } else {
        setFailure(
          failureMessage(problem, "Could not create the account. Try again."),
        );
      }
    } finally {
      setSending(false);
    }
  }

  return (
    <AuthCard heading="Accept your invitation" footer={<BackToSignIn />}>
      <Typography.Paragraph>
        You have been invited to {invitation.branch.name} as{" "}
        {invitation.role.name}.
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
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={{ name: invitation.name }}
        onFinish={(values) => void submit(values)}
      >
        <Form.Item label="Email" htmlFor="invitation-email">
          <Input id="invitation-email" value={invitation.email} readOnly />
        </Form.Item>
        <Form.Item
          name="name"
          label="Name"
          rules={[
            { required: true, whitespace: true, message: "Name is required." },
          ]}
        >
          <Input autoComplete="name" maxLength={100} />
        </Form.Item>
        <Form.Item
          name="password"
          label="Password"
          extra="At least 10 characters."
          rules={[{ required: true, message: "Password is required." }]}
        >
          <Input type="password" autoComplete="new-password" />
        </Form.Item>
        <Form.Item
          name="confirmPassword"
          label="Confirm password"
          dependencies={["password"]}
          rules={[
            { required: true, message: "Confirm the password." },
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
        <Button
          type="primary"
          htmlType="submit"
          block
          className="backroom-touch"
          loading={sending}
        >
          Create account
        </Button>
      </Form>
    </AuthCard>
  );
}
