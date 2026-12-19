import { request } from "./http";
import type {
  ChangePasswordRequest,
  ForgotPasswordRequest,
  LoginRequest,
  MeResponse,
  PermissionsResponse,
  ResetPasswordRequest,
  UpdateMeRequest,
} from "./index";

const base = "/api/v1/auth";

export const login = (body: LoginRequest) =>
  request<MeResponse>("POST", `${base}/login`, { body });

export const logout = () => request<void>("POST", `${base}/logout`);

export const getMe = () => request<MeResponse>("GET", `${base}/me`);

// The role and permissions in one branch. The branch is named in the header
// (`request` replaces it with the active branch when a page of one is shown).
export const getPermissions = (branchId: string) =>
  request<PermissionsResponse>("GET", `${base}/permissions`, {
    headers: { "X-Branch-Id": branchId },
  });

export const updateMe = (body: UpdateMeRequest) =>
  request<MeResponse>("PATCH", `${base}/me`, { body });

export const changePassword = (body: ChangePasswordRequest) =>
  request<void>("POST", `${base}/password`, { body });

export const forgotPassword = (body: ForgotPasswordRequest) =>
  request<void>("POST", `${base}/password/forgot`, { body });

export const resetPassword = (body: ResetPasswordRequest) =>
  request<void>("POST", `${base}/password/reset`, { body });
