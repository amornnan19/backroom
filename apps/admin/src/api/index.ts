// Types of the API, generated from apps/api/openapi.yaml into schema.d.ts by
// `pnpm gen:api`. Nothing here is written by hand except these aliases: a type
// that describes the API must come from the generated file, never be redeclared.
import type { components, operations } from "./schema";

export type { components, operations, paths } from "./schema";

export type Schemas = components["schemas"];

export type ApiError = Schemas["Error"];
export type Me = Schemas["Me"];
export type MeBranch = Schemas["MeBranch"];
export type Permissions = Schemas["Permissions"];
export type PermissionsResponse =
  operations["getPermissions"]["responses"][200]["content"]["application/json"];
export type CrudFilter = Schemas["CrudFilter"];
export type MeResponse = Schemas["MeResponse"];
export type LoginRequest = Schemas["LoginRequest"];
export type UpdateMeRequest = Schemas["UpdateMeRequest"];
export type ChangePasswordRequest = Schemas["ChangePasswordRequest"];
export type ForgotPasswordRequest = Schemas["ForgotPasswordRequest"];
export type ResetPasswordRequest = Schemas["ResetPasswordRequest"];
export type ListEnvelope = Schemas["ListEnvelope"];
export type CursorListEnvelope = Schemas["CursorListEnvelope"];
export type ManyEnvelope = Schemas["ManyEnvelope"];
export type ItemEnvelope = Schemas["ItemEnvelope"];
export type StockLevel = Schemas["StockLevel"];
export type StockMovement = Schemas["StockMovement"];
export type StockAdjustmentCreate = Schemas["StockAdjustmentCreate"];
export type StockAdjustment = Schemas["StockAdjustment"];
export type Supplier = Schemas["Supplier"];
export type SupplierCreate = Schemas["SupplierCreate"];
export type SupplierUpdate = Schemas["SupplierUpdate"];
export type Category = Schemas["Category"];
export type CategoryNode = Schemas["CategoryNode"];
export type CategoryCreate = Schemas["CategoryCreate"];
export type CategoryRename = Schemas["CategoryRename"];
export type CategoryMove = Schemas["CategoryMove"];
export type Product = Schemas["Product"];
export type ProductListItem = Schemas["ProductListItem"];
export type ProductVariant = Schemas["ProductVariant"];
export type ProductCreate = Schemas["ProductCreate"];
export type ProductUpdate = Schemas["ProductUpdate"];
export type ProductVariantInput = Schemas["ProductVariantInput"];
export type ProductImage = Schemas["ProductImage"];
export type UploadResponse = Schemas["UploadResponse"];
export type Role = Schemas["Role"];
export type RoleCreate = Schemas["RoleCreate"];
export type RoleUpdate = Schemas["RoleUpdate"];
export type PermissionResource = Schemas["PermissionResource"];
export type StaffMember = Schemas["StaffMember"];
export type StaffAssignment = Schemas["StaffAssignment"];
export type StaffUpdate = Schemas["StaffUpdate"];
export type Branch = Schemas["Branch"];
export type Invitation = Schemas["Invitation"];
export type InvitationCreate = Schemas["InvitationCreate"];
export type InvitationLookup = Schemas["InvitationLookupResponse"]["data"];
export type InvitationAcceptRequest = Schemas["InvitationAcceptRequest"];
export type Assignment = Schemas["Assignment"];
