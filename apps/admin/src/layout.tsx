import { ThemedSider } from "@refinedev/antd";
import { Layout, theme } from "antd";
import type { ComponentProps } from "react";

// The header holds nothing yet: there is no user menu until authentication
// exists. At narrow widths the sider's menu button is placed inside it.
export function Header() {
  const { token } = theme.useToken();

  return (
    <Layout.Header
      style={{
        height: 64,
        paddingInline: 24,
        backgroundColor: token.colorBgContainer,
        borderBottom: `1px solid ${token.colorBorderSecondary}`,
      }}
    />
  );
}

export function Sider(props: ComponentProps<typeof ThemedSider>) {
  return (
    <div className="backroom-sider">
      <ThemedSider {...props} />
    </div>
  );
}
