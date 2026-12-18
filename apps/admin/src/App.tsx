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
import { App as AntdApp, ConfigProvider } from "antd";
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
import { authProvider } from "./providers/auth-provider";
import {
  createCursorDataProvider,
  createDataProvider,
} from "./providers/data-provider";

// Created once: Refine compares the provider by identity.
const dataProvider = {
  default: createDataProvider(),
  cursor: createCursorDataProvider(),
};

export default function App() {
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
              { name: "dashboard", list: "/", meta: { label: "Dashboard" } },
            ]}
            options={{
              syncWithLocation: true,
              warnWhenUnsavedChanges: true,
              disableTelemetry: true,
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
