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
import { useEffect, useState } from "react";
import { BrowserRouter, Outlet, Route, Routes } from "react-router";
import "@ant-design/v5-patch-for-react-19";
import "@refinedev/antd/dist/reset.css";
import { RequireAuth, RequireGuest } from "./guards";
import { Header, Sider } from "./layout";
import { DashboardPage } from "./pages/dashboard";
import { ForgotPasswordPage } from "./pages/auth/forgot-password";
import { LoginPage } from "./pages/auth/login";
import { ResetPasswordPage } from "./pages/auth/reset-password";
import { ProfilePage } from "./pages/profile";
import {
  categoryIcon,
  dashboardIcon,
  productIcon,
  roleIcon,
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
import { StockListPage } from "./pages/stock/list";
import { SupplierListPage } from "./pages/suppliers/list";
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
                name: "suppliers",
                list: "/b/:branch/suppliers",
                meta: { label: "Suppliers", icon: supplierIcon },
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
                  <Route index element={<DashboardPage />} />
                  <Route path="categories" element={<CategoriesPage />} />
                  <Route path="products" element={<ProductListPage />} />
                  <Route path="products/new" element={<ProductCreatePage />} />
                  <Route
                    path="products/:id/edit"
                    element={<ProductEditPage />}
                  />
                  <Route path="stock" element={<StockListPage />} />
                  <Route path="suppliers" element={<SupplierListPage />} />
                  <Route path="roles" element={<RoleListPage />} />
                  <Route path="roles/new" element={<RoleCreatePage />} />
                  <Route path="roles/:id/edit" element={<RoleEditPage />} />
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
