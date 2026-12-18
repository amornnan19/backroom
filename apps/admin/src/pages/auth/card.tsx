import { Card, Typography, theme } from "antd";
import type { ReactNode } from "react";
import { Link } from "react-router";

// The frame of every signed-out page: one `main`, the product name above a
// centred card, and an optional line of links below it.
export function AuthCard({
  heading,
  children,
  footer,
}: {
  heading: string;
  children: ReactNode;
  footer?: ReactNode;
}) {
  const { token } = theme.useToken();

  return (
    <main
      className="backroom-auth"
      style={{ backgroundColor: token.colorBgLayout }}
    >
      <Typography.Text strong style={{ fontSize: 20 }}>
        Backroom
      </Typography.Text>
      <Card className="backroom-auth-card">
        <Typography.Title level={1} style={{ fontSize: 24, marginTop: 0 }}>
          {heading}
        </Typography.Title>
        {children}
      </Card>
      {footer}
    </main>
  );
}

export function BackToSignIn() {
  return (
    <Link className="backroom-auth-link" to="/login">
      Back to sign in
    </Link>
  );
}
