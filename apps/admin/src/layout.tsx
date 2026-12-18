import { ThemedSider } from "@refinedev/antd";
import { useGetIdentity, useLogout } from "@refinedev/core";
import { Button, Dropdown, Layout, Skeleton, theme } from "antd";
import { useState, type ComponentProps } from "react";
import { Link } from "react-router";
import type { Me } from "./api";
import { caretPath, Icon, userPath } from "./icons";

// The header holds the user menu on the right. At narrow widths the sider's
// menu button is placed inside it, on the left.
export function Header() {
  const { token } = theme.useToken();
  const { data: user, isLoading } = useGetIdentity<Me>();
  const { mutate: logout } = useLogout();
  const [open, setOpen] = useState(false);
  const name = user?.name || user?.email || "Account";

  return (
    <Layout.Header
      style={{
        height: 64,
        paddingInline: 24,
        display: "flex",
        alignItems: "center",
        justifyContent: "flex-end",
        backgroundColor: token.colorBgContainer,
        borderBottom: `1px solid ${token.colorBorderSecondary}`,
      }}
    >
      {isLoading ? (
        <Skeleton.Button active size="small" />
      ) : (
        <Dropdown
          trigger={["click"]}
          open={open}
          onOpenChange={setOpen}
          overlayClassName="backroom-user-menu-popup"
          menu={{
            items: [
              {
                key: "profile",
                label: <Link to="/profile">Profile</Link>,
              },
              { key: "logout", label: "Sign out", onClick: () => logout() },
            ],
          }}
        >
          <Button
            type="text"
            className="backroom-user-menu"
            aria-label={`Account menu, ${name}`}
            aria-haspopup="menu"
            aria-expanded={open}
          >
            <Icon path={userPath} />
            <span className="backroom-user-name">{name}</span>
            <Icon path={caretPath} />
          </Button>
        </Dropdown>
      )}
    </Layout.Header>
  );
}

// The header menu is the one place to sign out, so the sider's own `Logout`
// item is left out and only the resource items are drawn.
export function Sider(props: ComponentProps<typeof ThemedSider>) {
  return (
    <div className="backroom-sider">
      <ThemedSider {...props} render={({ items }) => items} />
    </div>
  );
}
