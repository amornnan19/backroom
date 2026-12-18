import { request } from "./http";
import type {
  ChangePasswordRequest,
  ForgotPasswordRequest,
  LoginRequest,
  MeResponse,
  ResetPasswordRequest,
  UpdateMeRequest,
} from "./index";

const base = "/api/v1/auth";

export const login = (body: LoginRequest) =>
  request<MeResponse>("POST", `${base}/login`, { body });

export const logout = () => request<void>("POST", `${base}/logout`);

export const getMe = () => request<MeResponse>("GET", `${base}/me`);

export const updateMe = (body: UpdateMeRequest) =>
  request<MeResponse>("PATCH", `${base}/me`, { body });

export const changePassword = (body: ChangePasswordRequest) =>
  request<void>("POST", `${base}/password`, { body });

export const forgotPassword = (body: ForgotPasswordRequest) =>
  request<void>("POST", `${base}/password/forgot`, { body });

export const resetPassword = (body: ResetPasswordRequest) =>
  request<void>("POST", `${base}/password/reset`, { body });
