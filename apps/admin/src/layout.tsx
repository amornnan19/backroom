import { ThemedSider } from "@refinedev/antd";
import {
  useGetIdentity,
  useGetToPath,
  useLogout,
  useParsed,
  useResourceParams,
} from "@refinedev/core";
import {
  Button,
  Dropdown,
  Grid,
  Layout,
  Menu,
  Select,
  Skeleton,
  theme,
} from "antd";
import { useState, type ComponentProps } from "react";
import { Link, useNavigate } from "react-router";
import type { Me } from "./api";
import { useNavItems } from "./access";
import { branchLabel, useShellBranch } from "./branch";
import { caretPath, Icon, userPath } from "./icons";

// Where the branch switcher leads: the list page of the resource on screen, in
// the chosen branch, with no query and no record (a product's edit page in
// another branch is its list). Refine fills the route's `:branch` from `meta`.
function BranchSwitcher() {
  const { branches, active } = useShellBranch();
  const { resource } = useParsed();
  const getToPath = useGetToPath();
  const navigate = useNavigate();
  const screens = Grid.useBreakpoint();
  const phone = screens.sm === false;

  if (branches.length === 0) {
    return null;
  }
  const only = branches[0];
  if (branches.length === 1 && only) {
    // The code alone on a phone, as the select shows it there.
    return (
      <span className="backroom-branch-label" title={branchLabel(only)}>
        {phone ? only.code : branchLabel(only)}
      </span>
    );
  }
  function choose(code: string) {
    const to = resource?.list
      ? getToPath({ resource, action: "list", meta: { branch: code } })
      : undefined;
    // The select is controlled by the URL: when a page with unsaved changes
    // keeps the user on it, it shows the old branch again.
    navigate(to ?? `/b/${code}`);
  }
  return (
    <Select
      aria-label="Branch"
      className="backroom-branch-select"
      size={phone ? "large" : "middle"}
      placeholder="Choose a branch"
      value={active?.code ?? null}
      options={branches.map((branch) => ({
        value: branch.code,
        label: branchLabel(branch),
        short: branch.code,
      }))}
      // Closed, a phone shows the code alone; the list has the names.
      optionLabelProp={phone ? "short" : "label"}
      popupMatchSelectWidth={false}
      onChange={choose}
    />
  );
}

// The header holds the branch switcher and the user menu on the right. At
// narrow widths the sider's menu button is placed inside it, on the left.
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
        gap: 12,
        backgroundColor: token.colorBgContainer,
        borderBottom: `1px solid ${token.colorBorderSecondary}`,
      }}
    >
      {isLoading ? (
        <Skeleton.Button active size="small" />
      ) : (
        <>
          <BranchSwitcher />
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
        </>
      )}
    </Layout.Header>
  );
}

// The header menu is the one place to sign out, so the sider's own `Logout`
// item is left out. The items are drawn here too: `ThemedSider` links each to
// the resource's route as written (`/b/:branch/products`), while `useMenu`
// fills the route's parameters in. They lead to the branch the page is in; on
// a page outside any branch (the profile) to the default one.
//
// A resource that is a second view of another (`stock-movements` of Stock)
// names that resource's menu item in `meta.menuParent`: the item stays
// selected on every page of the group. Refine's own `meta.parent` would nest
// the views in a submenu, and its `selectedKey` only knows the page's own
// resource, so the class is set here.
//
// Only the items the user may list are drawn (the dashboard: show); until the
// permissions are known there are none.
export function Sider(props: ComponentProps<typeof ThemedSider>) {
  const { fallback } = useShellBranch();
  const meta = fallback ? { branch: fallback.code } : {};
  const menuItems = useNavItems();
  const { resource } = useResourceParams();
  const group = resource?.meta?.menuParent ?? resource?.name;
  return (
    <div className="backroom-sider">
      <ThemedSider
        {...props}
        meta={meta}
        render={() =>
          menuItems.map((item) => (
            <Menu.Item
              key={item.key}
              icon={item.icon}
              className={item.name === group ? "ant-menu-item-selected" : ""}
            >
              <Link to={item.route ?? ""}>{item.label}</Link>
            </Menu.Item>
          ))
        }
      />
    </div>
  );
}
