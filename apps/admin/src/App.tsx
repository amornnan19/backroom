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
  supplierIcon,
} from "./icons";
import { CategoriesPage } from "./pages/categories";
import { ProductCreatePage } from "./pages/products/create";
import { ProductEditPage } from "./pages/products/edit";
import { ProductListPage } from "./pages/products/list";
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

export default function App() {
  const [queryClient] = useState(createQueryClient);
  useEffect(() => {
    registerDataCache(queryClient);
    return () => registerDataCache(undefined);
  }, [queryClient]);

  return (
    <BrowserRouter>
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
                list: "/",
                meta: { label: "Dashboard", icon: dashboardIcon },
              },
              {
                name: "categories",
                list: "/categories",
                meta: { label: "Categories", icon: categoryIcon },
              },
              {
                name: "products",
                list: "/products",
                create: "/products/new",
                edit: "/products/:id/edit",
                meta: { label: "Products", icon: productIcon },
              },
              {
                name: "suppliers",
                list: "/suppliers",
                meta: { label: "Suppliers", icon: supplierIcon },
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
                <Route index element={<DashboardPage />} />
                <Route path="/categories" element={<CategoriesPage />} />
                <Route path="/products" element={<ProductListPage />} />
                <Route path="/products/new" element={<ProductCreatePage />} />
                <Route
                  path="/products/:id/edit"
                  element={<ProductEditPage />}
                />
                <Route path="/suppliers" element={<SupplierListPage />} />
                <Route path="/profile" element={<ProfilePage />} />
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
