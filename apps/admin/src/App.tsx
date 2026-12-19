import { Refine } from "@refinedev/core";
import {
  ErrorComponent,
  RefineThemes,
  ThemedLayout,
  useNotificationProvider,
} from "@refinedev/antd";
import routerProvider, {
  UnsavedChangesNotifier,
} from "@refinedev/react-router";
import { keepPreviousData, QueryClient } from "@tanstack/react-query";
import { App as AntdApp, ConfigProvider } from "antd";
import { useEffect, useState, type ReactNode } from "react";
import { BrowserRouter, Outlet, Route, Routes } from "react-router";
import "@ant-design/v5-patch-for-react-19";
import "@refinedev/antd/dist/reset.css";
import {
  Landing,
  RequireAuth,
  RequireGuest,
  RequirePermission,
} from "./guards";
import { Header, Sider } from "./layout";
import { DashboardPage } from "./pages/dashboard";
import { ForgotPasswordPage } from "./pages/auth/forgot-password";
import { LoginPage } from "./pages/auth/login";
import { AcceptInvitationPage } from "./pages/auth/accept-invitation";
import { ResetPasswordPage } from "./pages/auth/reset-password";
import { ProfilePage } from "./pages/profile";
import {
  categoryIcon,
  dashboardIcon,
  productIcon,
  roleIcon,
  staffIcon,
  stockIcon,
  supplierIcon,
} from "./icons";
import { BranchGate, LegacyRedirect, OutsideBranch } from "./branch";
import { CategoriesPage } from "./pages/categories";
import { ProductCreatePage } from "./pages/products/create";
import { ProductEditPage } from "./pages/products/edit";
import { ProductListPage } from "./pages/products/list";
import { RoleCreatePage } from "./pages/roles/create";
import { RoleEditPage } from "./pages/roles/edit";
import { RoleListPage } from "./pages/roles/list";
import { StaffEditPage } from "./pages/staff/edit";
import { StaffListPage } from "./pages/staff/list";
import { StockListPage } from "./pages/stock/list";
import { StockMovementsPage } from "./pages/stock/movements";
import { SupplierListPage } from "./pages/suppliers/list";
import { createAccessControlProvider } from "./providers/access-control";
import { authProvider, registerDataCache } from "./providers/auth-provider";
import {
  createCursorDataProvider,
  createDataProvider,
} from "./providers/data-provider";

// Created once: Refine compares the provider by identity.
const dataProvider = {
  default: createDataProvider(),
  cursor: createCursorDataProvider(),
};

// Refine builds its own client unless given one, and then adds these two
// defaults; a client passed in has to carry them. The auth provider needs the
// client to empty the cache when a session ends.
function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        refetchOnWindowFocus: false,
        placeholderData: keepPreviousData,
      },
    },
  });
}

// A page of a branch, shown only to a user who holds `action` on `resource`.
// A form page passes `keep`: what the user can no longer do when the
// permission goes while the form is open (see `RequirePermission`).
function guard(
  resource: string,
  action: string,
  page: ReactNode,
  keep?: string,
) {
  return (
    <RequirePermission
      resource={resource}
      action={action}
      {...(keep ? { keep } : {})}
    >
      {page}
    </RequirePermission>
  );
}

const legacyPaths = [
  "/",
  "/categories",
  "/products",
  "/products/new",
  "/products/:id/edit",
  "/suppliers",
  "/roles",
];

export default function App() {
  const [queryClient] = useState(createQueryClient);
  // Created once with the client, which it reads permissions through.
  const [accessControlProvider] = useState(() =>
    createAccessControlProvider(queryClient),
  );
  useEffect(() => {
    registerDataCache(queryClient);
    return () => registerDataCache(undefined);
  }, [queryClient]);

  return (
    // Navigations are not transitions. `BranchGate` sets the active branch and
    // empties the cache while it renders; as a transition that render ran
    // while the previous branch's page was still on screen, which then
    // refetched with the new branch's header and showed its rows under the old
    // branch's name.
    <BrowserRouter useTransitions={false}>
      <ConfigProvider theme={RefineThemes.Blue}>
        <AntdApp>
          <Refine
            routerProvider={routerProvider}
            authProvider={authProvider}
            accessControlProvider={accessControlProvider}
            dataProvider={dataProvider}
            notificationProvider={useNotificationProvider}
            resources={[
              {
                name: "dashboard",
                list: "/b/:branch",
                meta: { label: "Dashboard", icon: dashboardIcon },
              },
              {
                name: "categories",
                list: "/b/:branch/categories",
                meta: { label: "Categories", icon: categoryIcon },
              },
              {
                name: "products",
                list: "/b/:branch/products",
                create: "/b/:branch/products/new",
                edit: "/b/:branch/products/:id/edit",
                meta: { label: "Products", icon: productIcon },
              },
              {
                name: "stock-levels",
                list: "/b/:branch/stock",
                meta: { label: "Stock", icon: stockIcon },
              },
              {
                // A second view of the Stock page: no sider item of its own.
                name: "stock-movements",
                list: "/b/:branch/stock/movements",
                meta: {
                  label: "Stock movements",
                  hide: true,
                  menuParent: "stock-levels",
                },
              },
              {
                name: "suppliers",
                list: "/b/:branch/suppliers",
                meta: { label: "Suppliers", icon: supplierIcon },
              },
              {
                name: "staff",
                list: "/b/:branch/staff",
                edit: "/b/:branch/staff/:id/edit",
                meta: { label: "Staff", icon: staffIcon },
              },
              {
                name: "roles",
                list: "/b/:branch/roles",
                create: "/b/:branch/roles/new",
                edit: "/b/:branch/roles/:id/edit",
                meta: { label: "Roles", icon: roleIcon },
              },
            ]}
            options={{
              syncWithLocation: true,
              warnWhenUnsavedChanges: true,
              disableTelemetry: true,
              reactQuery: { clientConfig: queryClient },
              title: { text: "Backroom", icon: null },
            }}
          >
            <Routes>
              <Route
                element={
                  <RequireAuth>
                    <ThemedLayout Header={Header} Sider={Sider}>
                      <Outlet />
                    </ThemedLayout>
                  </RequireAuth>
                }
              >
                <Route path="/b/:branch" element={<BranchGate />}>
                  <Route
                    index
                    element={
                      <Landing>
                        <DashboardPage />
                      </Landing>
                    }
                  />
                  <Route
                    path="categories"
                    element={guard("categories", "list", <CategoriesPage />)}
                  />
                  <Route
                    path="products"
                    element={guard("products", "list", <ProductListPage />)}
                  />
                  <Route
                    path="products/new"
                    element={guard(
                      "products",
                      "create",
                      <ProductCreatePage />,
                      "create products",
                    )}
                  />
                  <Route
                    path="products/:id/edit"
                    element={guard(
                      "products",
                      "edit",
                      <ProductEditPage />,
                      "edit this product",
                    )}
                  />
                  <Route
                    path="stock"
                    element={guard(
                      "stock-levels",
                      "list",
                      <StockListPage />,
                      "adjust stock in this branch",
                    )}
                  />
                  <Route
                    path="stock/movements"
                    element={guard(
                      "stock-movements",
                      "list",
                      <StockMovementsPage />,
                    )}
                  />
                  <Route
                    path="suppliers"
                    element={guard("suppliers", "list", <SupplierListPage />)}
                  />
                  <Route
                    path="staff"
                    element={guard("staff", "list", <StaffListPage />)}
                  />
                  <Route
                    path="staff/:id/edit"
                    element={guard(
                      "staff",
                      "edit",
                      <StaffEditPage />,
                      "edit this person",
                    )}
                  />
                  <Route
                    path="roles"
                    element={guard("roles", "list", <RoleListPage />)}
                  />
                  <Route
                    path="roles/new"
                    element={guard(
                      "roles",
                      "create",
                      <RoleCreatePage />,
                      "create roles",
                    )}
                  />
                  <Route
                    path="roles/:id/edit"
                    element={guard(
                      "roles",
                      "edit",
                      <RoleEditPage />,
                      "edit this role",
                    )}
                  />
                  <Route path="*" element={<ErrorComponent />} />
                </Route>
                <Route
                  path="/profile"
                  element={
                    <OutsideBranch>
                      <ProfilePage />
                    </OutsideBranch>
                  }
                />
                {/* Addresses from before the branch was in the URL. */}
                {legacyPaths.map((path) => (
                  <Route key={path} path={path} element={<LegacyRedirect />} />
                ))}
                <Route path="*" element={<ErrorComponent />} />
              </Route>
              {/* Open to a signed-in user too: the page tells them to sign out. */}
              <Route
                path="/accept-invitation"
                element={<AcceptInvitationPage />}
              />
              <Route
                element={
                  <RequireGuest>
                    <Outlet />
                  </RequireGuest>
                }
              >
                <Route path="/login" element={<LoginPage />} />
                <Route
                  path="/forgot-password"
                  element={<ForgotPasswordPage />}
                />
                <Route path="/reset-password" element={<ResetPasswordPage />} />
              </Route>
            </Routes>
            <UnsavedChangesNotifier />
          </Refine>
        </AntdApp>
      </ConfigProvider>
    </BrowserRouter>
  );
}
