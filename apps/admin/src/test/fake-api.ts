import { vi } from "vitest";
import type {
  Branch,
  Category,
  Invitation,
  StaffAssignment,
  StaffMember,
  CategoryNode,
  Me,
  MeBranch,
  Product,
  ProductListItem,
  PermissionResource,
  ProductVariant,
  Role,
  StockLevel,
  StockMovement,
  Supplier,
} from "../api";

// A stand-in for the API's authentication endpoints, installed as `fetch`.
// It records every call and keeps one flag: whether a session exists.

// The two branches of the seed, and a third the user is not in.
export const branch = {
  bkk: "0194a8f0-0000-7000-8000-0000000000b1",
  cnx: "0194a8f0-0000-7000-8000-0000000000b2",
  hkt: "0194a8f0-0000-7000-8000-0000000000b3",
};

export const bkk: MeBranch = {
  id: branch.bkk,
  code: "BKK",
  name: "Bangkok",
  role: "owner",
};
export const cnx: MeBranch = {
  id: branch.cnx,
  code: "CNX",
  name: "Chiang Mai",
  role: "owner",
};

export const user: Me = {
  id: "0194a8f0-0000-7000-8000-000000000001",
  email: "owner@backroom.test",
  name: "Owner Example",
  locale: "en",
  branches: [bkk, cnx],
};
export const password = "correct horse battery";
export const csrf = "test-csrf-token";

export type Call = {
  method: string;
  path: string;
  headers: Headers;
  body: unknown;
};

type Handler = (call: Call) => Response | Promise<Response>;

export function json(
  status: number,
  body: unknown,
  headers: Record<string, string> = {},
): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

export function empty(status = 204): Response {
  return new Response(null, { status });
}

export function apiError(
  status: number,
  message: string,
  errors?: Record<string, string[]>,
  headers?: Record<string, string>,
): Response {
  return json(status, { statusCode: status, message, errors }, headers);
}

// The suppliers the fake API starts with: the first is used by a purchase
// order, so deleting it is a 409 `record is in use`, as in the real API.
export const usedSupplierId = "0194a8f0-0000-7000-8000-0000000000a1";

// A stock level and the branch it belongs to (the API row has no branch: the
// branch is the header's).
export type StockRow = StockLevel & { branch_id: string };

// The levels the fake API starts with: three in Bangkok and two in Chiang Mai.
// One SKU is in both with other numbers, so a row of one branch on the screen
// of the other is easy to tell.
export function seedStock(): StockRow[] {
  const row = (
    n: number,
    branch_id: string,
    sku: string,
    variant: string,
    product: string,
    on_hand: number,
    reserved: number,
  ): StockRow => ({
    id: `0194a8f0-0000-7000-8000-0000000004${n.toString(16).padStart(2, "0")}`,
    branch_id,
    variant: {
      id: `0194a8f0-0000-7000-8000-0000000005${n.toString(16).padStart(2, "0")}`,
      sku,
      name: variant,
    },
    product: {
      id: `0194a8f0-0000-7000-8000-0000000006${n.toString(16).padStart(2, "0")}`,
      sku: sku.split("-").slice(0, 2).join("-"),
      name: product,
    },
    on_hand,
    reserved,
    available: on_hand - reserved,
    version: 1,
    created_at: "2026-12-01T08:00:00Z",
    updated_at: `2026-12-1${n}T07:05:00Z`,
  });
  return [
    row(1, branch.bkk, "TS-BASIC-M", "M", "Basic T-Shirt", 12, 2),
    row(2, branch.bkk, "TS-BASIC-L", "L", "Basic T-Shirt", 7, 0),
    row(3, branch.bkk, "JE-SLIM-32", "32", "Slim Jeans", 3, 1),
    row(4, branch.cnx, "TS-BASIC-M", "M", "Basic T-Shirt", 40, 5),
    row(5, branch.cnx, "BG-TOTE-ONE", "One size", "Canvas Tote", 9, 0),
  ];
}

// A ledger row and the branch it belongs to.
export type MovementRow = StockMovement & { branch_id: string };

function movementId(n: number): string {
  return `0194a8f0-0000-7000-8000-${(0x700000 + n).toString(16).padStart(12, "0")}`;
}

const reasonCycle: StockMovement["reason"][] = [
  "purchase",
  "sale",
  "return",
  "adjustment",
  "transfer",
];

// The ledger the fake API starts with: 45 movements in Bangkok (3 pages of 20,
// 20 and 5), the newest first by id, over its three variants, and 2 in Chiang
// Mai. Movement 1 is the oldest. Every 4th has no staff member and every 3rd
// no note.
export function seedMovements(): MovementRow[] {
  const bkkLevels = seedStock().filter((row) => row.branch_id === branch.bkk);
  const make = (
    n: number,
    branch_id: string,
    level: StockRow,
    reason: StockMovement["reason"],
  ): MovementRow => ({
    id: movementId(n),
    branch_id,
    created_at: `2026-12-${String(1 + Math.floor(n / 4)).padStart(2, "0")}T${String(8 + (n % 10)).padStart(2, "0")}:00:00Z`,
    variant: level.variant,
    product: level.product,
    delta: reason === "sale" ? -n : n,
    reason,
    order_id: null,
    purchase_order_id: null,
    staff: n % 4 === 0 ? null : { id: user.id, name: user.name },
    note: n % 3 === 0 ? null : `Movement number ${n}`,
  });
  const rows: MovementRow[] = [];
  for (let n = 1; n <= 45; n++) {
    rows.push(make(n, branch.bkk, bkkLevels[n % 3]!, reasonCycle[n % 5]!));
  }
  const cnx = seedStock().filter((row) => row.branch_id === branch.cnx);
  rows.push(make(46, branch.cnx, cnx[0]!, "purchase"));
  rows.push(make(47, branch.cnx, cnx[1]!, "sale"));
  return rows;
}

export function seedSuppliers(): Supplier[] {
  const row = (
    n: number,
    name: string,
    phone: string | null,
    email: string | null,
  ): Supplier => ({
    id: `0194a8f0-0000-7000-8000-0000000000a${n}`,
    name,
    phone,
    email,
    version: 1,
    created_at: `2026-12-0${n}T08:00:00Z`,
    updated_at: `2026-12-1${n}T07:05:00Z`,
  });
  return [
    row(1, "Example Textiles Co.", "000-000-0001", "sales@textiles.test"),
    row(2, "Sample Accessories Ltd.", null, "orders@accessories.test"),
    row(3, "Baan Suan Textiles", "000-000-0003", null),
    row(4, "Siam Paper Supply", null, null),
  ];
}

// The categories the fake API starts with, as the real seed lays them out
// (positions are among siblings):
//
//   Clothing [0] (no products)
//     Tops [0] (1 product)
//       T-Shirts [0] (3 products)
//     Bottoms [1] (1 product)
//   Accessories [1] (no products)
//     Bags [0] (1 product)
//     Hats [1] (no products: the one that can be deleted)
export const cat = {
  clothing: "0194a8f0-0000-7000-8000-0000000000c1",
  tops: "0194a8f0-0000-7000-8000-0000000000c2",
  tshirts: "0194a8f0-0000-7000-8000-0000000000c3",
  bottoms: "0194a8f0-0000-7000-8000-0000000000c4",
  accessories: "0194a8f0-0000-7000-8000-0000000000c5",
  bags: "0194a8f0-0000-7000-8000-0000000000c6",
  hats: "0194a8f0-0000-7000-8000-0000000000c7",
  missing: "0194a8f0-0000-7000-8000-0000000000cf",
};

export function seedCategories(): Category[] {
  const row = (
    id: string,
    name: string,
    parent: string | null,
    position: number,
  ): Category => ({
    id,
    name,
    parent_id: parent,
    position,
    version: 1,
    created_at: "2026-12-01T08:00:00Z",
    updated_at: "2026-12-01T08:00:00Z",
  });
  return [
    row(cat.clothing, "Clothing", null, 0),
    row(cat.tops, "Tops", cat.clothing, 0),
    row(cat.tshirts, "T-Shirts", cat.tops, 0),
    row(cat.bottoms, "Bottoms", cat.clothing, 1),
    row(cat.accessories, "Accessories", null, 1),
    row(cat.bags, "Bags", cat.accessories, 0),
    row(cat.hats, "Hats", cat.accessories, 1),
  ];
}

// The products the fake API starts with, as the real seed lays them out. Every
// variant but the belt's has stock or order history (so removing it is a 409
// `record is in use`), and the cap is a draft that has history: deleting it is
// a 409 too.
export const prod = {
  tshirt: "0194a8f0-0000-7000-8000-0000000000e1",
  oxford: "0194a8f0-0000-7000-8000-0000000000e2",
  jeans: "0194a8f0-0000-7000-8000-0000000000e3",
  tote: "0194a8f0-0000-7000-8000-0000000000e4",
  cap: "0194a8f0-0000-7000-8000-0000000000e5",
  belt: "0194a8f0-0000-7000-8000-0000000000e6",
  missing: "0194a8f0-0000-7000-8000-0000000000ef",
};

export const variantId = (n: number) =>
  `0194a8f0-0000-7000-8000-0000000000f${n.toString(16)}`;

export function seedProducts(): Product[] {
  const variant = (
    n: number,
    sku: string,
    name: string,
    delta = 0,
  ): ProductVariant => ({
    id: variantId(n),
    sku,
    name,
    price_delta: delta,
    version: 1,
  });
  const row = (
    n: number,
    id: string,
    sku: string,
    name: string,
    category: string,
    status: Product["status"],
    price: number,
    cost: number,
    variants: ProductVariant[],
  ): Product => ({
    id,
    sku,
    name,
    status,
    price,
    cost_price: cost,
    category: { id: category, name: "" },
    image: null,
    variant_count: variants.length,
    version: 1,
    created_at: `2026-12-0${n}T08:00:00Z`,
    updated_at: `2026-12-1${n}T07:05:00Z`,
    variants,
  });
  return [
    row(
      1,
      prod.tshirt,
      "TSHIRT-BASIC",
      "Basic T-Shirt",
      cat.tshirts,
      "active",
      29000,
      12000,
      [
        variant(1, "TSHIRT-BASIC-L", "Basic T-Shirt L"),
        variant(2, "TSHIRT-BASIC-M", "Basic T-Shirt M"),
        variant(3, "TSHIRT-BASIC-S", "Basic T-Shirt S"),
      ],
    ),
    row(
      2,
      prod.oxford,
      "SHIRT-OXFORD",
      "Oxford Shirt",
      cat.tops,
      "active",
      79000,
      35000,
      [
        variant(4, "SHIRT-OXFORD-L", "Oxford Shirt L", 2000),
        variant(5, "SHIRT-OXFORD-M", "Oxford Shirt M"),
      ],
    ),
    row(
      3,
      prod.jeans,
      "JEANS-SLIM",
      "Slim Jeans",
      cat.bottoms,
      "active",
      119000,
      55000,
      [
        variant(6, "JEANS-SLIM-30", "Slim Jeans 30"),
        variant(7, "JEANS-SLIM-32", "Slim Jeans 32"),
      ],
    ),
    row(
      4,
      prod.tote,
      "TOTE-CANVAS",
      "Canvas Tote",
      cat.bags,
      "active",
      45000,
      18000,
      [variant(8, "TOTE-CANVAS-NAT", "Canvas Tote Natural")],
    ),
    row(5, prod.cap, "CAP-DAD", "Dad Cap", cat.hats, "draft", 25000, 9000, [
      variant(9, "CAP-DAD-BLK", "Dad Cap Black"),
      variant(10, "CAP-DAD-NVY", "Dad Cap Navy"),
    ]),
    row(
      6,
      prod.belt,
      "BELT-LEATHER",
      "Leather Belt",
      cat.accessories,
      "archived",
      59000,
      25000,
      [
        variant(11, "BELT-LEATHER-BLK", "Leather Belt Black"),
        variant(12, "BELT-LEATHER-BRN", "Leather Belt Brown"),
      ],
    ),
  ];
}

// The variants stock or an order refers to.
export function seedVariantsInUse(): Set<string> {
  return new Set([1, 2, 3, 4, 5, 6, 7, 8, 9, 10].map((n) => variantId(n)));
}

export function seedProductCounts(): Record<string, number> {
  return {
    [cat.tops]: 1,
    [cat.tshirts]: 3,
    [cat.bottoms]: 1,
    [cat.bags]: 1,
  };
}

// The API's validation of a supplier body (apps/api/internal/suppliers):
// trimmed values, at most 200, 50 and 254 characters, no control character, a
// phone of digits, spaces and + - ( ) with at least one digit, an email with
// one @ and no white space (stored lower-cased), and a blank phone or email
// stored as null. `only` limits the check to the fields the body carries
// (PATCH); `name` is never null.
// eslint-disable-next-line no-control-regex
const controlCharacter = /[\u0000-\u001f\u007f]/;

function checkSupplierBody(
  body: Record<string, unknown>,
  partial: boolean,
): { errors: Record<string, string[]>; values: Partial<Supplier> } {
  const errors: Record<string, string[]> = {};
  const values: Partial<Supplier> = {};
  const add = (field: string, message: string) =>
    (errors[field] = [...(errors[field] ?? []), message]);

  if (!partial || "name" in body) {
    const raw = body["name"];
    const name = typeof raw === "string" ? raw.trim() : "";
    if (controlCharacter.test(name)) {
      add("name", "contains an invalid character");
    } else if (name === "") {
      add("name", "is required");
    } else if ([...name].length > 200) {
      add("name", "must be at most 200 characters");
    } else {
      values.name = name;
    }
  }
  for (const field of ["phone", "email"] as const) {
    if (partial && !(field in body)) {
      continue;
    }
    const raw = body[field];
    const value = typeof raw === "string" ? raw.trim() : "";
    if (value === "") {
      values[field] = null;
    } else if (controlCharacter.test(value)) {
      add(field, "contains an invalid character");
    } else if (field === "phone") {
      if ([...value].length > 50) {
        add(field, "must be at most 50 characters");
      }
      if (!/^[0-9 +\-()]+$/.test(value) || !/[0-9]/.test(value)) {
        add(field, "must be a phone number");
      }
      values.phone = value;
    } else {
      const email = value.toLowerCase();
      if (!/^[^@\s]+@[^@\s]+$/.test(email) || [...email].length > 254) {
        add(field, "must be a valid email address");
      }
      values.email = email;
    }
  }
  return { errors, values };
}

// The permission catalogue as the API serves it (apps/api/internal/perm), and
// the roles of the seed. `owner` is the one member who can still manage roles
// and staff: a change that takes roles:edit or staff:edit from it is refused,
// as the API's lockout rule does.
const crudActions = ["list", "show", "create", "edit", "delete"];
export const catalogue: PermissionResource[] = [
  { resource: "dashboard", actions: ["show"] },
  {
    resource: "products",
    actions: [...crudActions, "view_cost"],
  },
  { resource: "categories", actions: crudActions },
  { resource: "suppliers", actions: crudActions },
  { resource: "uploads", actions: ["create"] },
  { resource: "stock", actions: ["list", "show", "adjust"] },
  {
    resource: "purchase-orders",
    actions: ["list", "show", "create", "edit"],
  },
  {
    resource: "orders",
    actions: ["list", "show", "create", "edit", "refund"],
  },
  { resource: "customers", actions: ["list", "show"] },
  { resource: "audit-logs", actions: ["list"] },
  { resource: "branches", actions: crudActions },
  { resource: "staff", actions: crudActions },
  { resource: "roles", actions: crudActions },
];
export const allPermissions = catalogue.flatMap((r) =>
  r.actions.map((a) => `${r.resource}:${a}`),
);

export const role = {
  owner: "0194a8f0-0000-7000-8000-0000000000c1",
  manager: "0194a8f0-0000-7000-8000-0000000000c2",
  cashier: "0194a8f0-0000-7000-8000-0000000000c3",
  stocker: "0194a8f0-0000-7000-8000-0000000000c4",
  gone: "0194a8f0-0000-7000-8000-0000000000cf",
};

export function seedRoles(): Role[] {
  const at = "2026-12-01T09:00:00Z";
  const make = (
    id: string,
    name: string,
    permissions: string[],
    staff_count: number,
  ): Role => ({
    id,
    name,
    permissions: [...permissions].sort(),
    staff_count,
    version: 1,
    created_at: at,
    updated_at: at,
  });
  return [
    make(role.owner, "owner", allPermissions, 1),
    make(
      role.manager,
      "manager",
      allPermissions.filter(
        (p) => !/^(branches|staff|roles):(create|edit|delete)$/.test(p),
      ),
      2,
    ),
    make(
      role.cashier,
      "cashier",
      [
        "categories:list",
        "categories:show",
        "products:list",
        "products:show",
        "customers:list",
        "customers:show",
        "stock:list",
        "stock:show",
        "orders:list",
        "orders:show",
        "orders:create",
      ],
      3,
    ),
    make(role.stocker, "Stocker", ["stock:list", "stock:show"], 0),
  ];
}

// The permissions of one of the seeded roles, by name (`owner`, `manager`,
// `cashier`).
export function permissionsOf(name: "owner" | "manager" | "cashier"): string[] {
  const found = seedRoles().find((row) => row.name === name);
  if (!found) {
    throw new Error(`no seeded role ${name}`);
  }
  return found.permissions;
}

// The branches the fake API knows (the user is in the first two).
export const allBranches: Branch[] = [
  { id: branch.bkk, code: "BKK", name: "Bangkok", is_active: true },
  { id: branch.cnx, code: "CNX", name: "Chiang Mai", is_active: true },
  { id: branch.hkt, code: "HKT", name: "Phuket", is_active: true },
];

export const person = {
  owner: user.id,
  manager: "0194a8f0-0000-7000-8000-0000000000d2",
  cashier: "0194a8f0-0000-7000-8000-0000000000d3",
  former: "0194a8f0-0000-7000-8000-0000000000d4",
  // Holds more than the user does: nobody may change them (decision 7).
  overlord: "0194a8f0-0000-7000-8000-0000000000d5",
  gone: "0194a8f0-0000-7000-8000-0000000000df",
};

export function seedStaff(): StaffMember[] {
  const at = "2026-12-01T09:00:00Z";
  const assignment = (
    b: Branch,
    roleId: string,
    roleName: string,
  ): StaffMember["branches"][number] => ({
    branch: b,
    role: { id: roleId, name: roleName },
    version: 1,
    editable: true,
    reason: null,
  });
  const make = (
    id: string,
    name: string,
    email: string,
    is_active: boolean,
    branches: StaffMember["branches"],
  ): StaffMember => ({
    id,
    name,
    email,
    is_active,
    locale: "en",
    branches,
    version: 1,
    created_at: at,
    updated_at: at,
  });
  const [b1, b2] = allBranches as [Branch, Branch];
  return [
    make(person.owner, "Owner Example", "owner@backroom.test", true, [
      assignment(b1, role.owner, "owner"),
      assignment(b2, role.owner, "owner"),
    ]),
    make(person.manager, "Mali Manager", "mali@backroom.test", true, [
      assignment(b1, role.manager, "manager"),
    ]),
    make(person.cashier, "Chai Cashier", "chai@backroom.test", true, [
      assignment(b1, role.cashier, "cashier"),
    ]),
    make(person.former, "Former Staff", "former@backroom.test", false, [
      assignment(b1, role.cashier, "cashier"),
    ]),
    make(person.overlord, "Ola Overlord", "ola@backroom.test", true, []),
  ];
}

// 43 characters each, as the API's tokens are.
export const inviteToken = {
  valid: "validvalidvalidvalidvalidvalidvalidvalidvali",
  weak: "weakweakweakweakweakweakweakweakweakweakweakw",
  gone: "gonegonegonegonegonegonegonegonegonegonegonegon",
  busy: "busybusybusybusybusybusybusybusybusybusybusyb",
};

export const invitation = {
  pending: "0194a8f0-0000-7000-8000-0000000000e1",
  expired: "0194a8f0-0000-7000-8000-0000000000e2",
  accepted: "0194a8f0-0000-7000-8000-0000000000e3",
  revoked: "0194a8f0-0000-7000-8000-0000000000e4",
  // Its role grants more than the user holds (decision 7).
  big: "0194a8f0-0000-7000-8000-0000000000e5",
};

export function seedInvitations(): Invitation[] {
  const make = (
    id: string,
    email: string,
    status: Invitation["status"],
    day: number,
  ): Invitation => ({
    id,
    email,
    name: `Invited ${status}`,
    branch: { id: branch.bkk, code: "BKK", name: "Bangkok" },
    role: { id: role.cashier, name: "cashier" },
    status,
    invited_by: { id: user.id, name: user.name },
    expires_at: `2026-12-2${day}T09:00:00Z`,
    accepted_at: status === "accepted" ? "2026-12-02T09:00:00Z" : null,
    revoked_at: status === "revoked" ? "2026-12-02T09:00:00Z" : null,
    version: 1,
    created_at: `2026-12-0${day}T09:00:00Z`,
  });
  return [
    make(invitation.pending, "new.hire@backroom.test", "pending", 5),
    make(invitation.expired, "late@backroom.test", "expired", 1),
    make(invitation.accepted, "joined@backroom.test", "accepted", 2),
    make(invitation.revoked, "withdrawn@backroom.test", "revoked", 3),
    {
      ...make(invitation.big, "big@backroom.test", "pending", 4),
      role: { id: role.owner, name: "owner" },
    },
  ];
}

export function installFakeApi({ signedIn = false } = {}) {
  const state = {
    signedIn,
    name: user.name,
    locale: user.locale,
    // The branches the signed-in user belongs to.
    branches: [bkk, cnx] as MeBranch[],
    stock: seedStock(),
    movements: seedMovements(),
    movementSeq: 100,
    suppliers: seedSuppliers(),
    categories: seedCategories(),
    productCounts: seedProductCounts(),
    products: seedProducts(),
    variantsInUse: seedVariantsInUse(),
    roles: seedRoles(),
    staff: seedStaff(),
    branchList: allBranches.map((b) => ({ ...b })),
    invitations: seedInvitations(),
    // People nobody but an owner may change (decision 7), and the people
    // whose deactivation or demotion would leave nobody to manage staff.
    holdsMore: new Set<string>([person.overlord]),
    lockout: new Set<string>(),
    // The branches the user lacks staff:edit in (the API's 403).
    noStaffEdit: new Set<string>(),
    // Invitations are refused (429) once this many have been sent.
    invitationLimit: 20,
    sent: 0,
    // The invitation each token opens; the accounts made by accepting.
    tokens: {
      [inviteToken.valid]: invitation.pending,
      [inviteToken.weak]: invitation.pending,
      [inviteToken.busy]: invitation.pending,
    } as Record<string, string>,
    accepted: [] as { token: string; password: string; name?: string }[],
    // What the signed-in user holds over global data (`global_permissions`):
    // the only permissions they can add to a role.
    held: [...allPermissions],
    // Roles an open invitation names: deleting one is a 409.
    openInvitationRoles: [] as string[],
    // What the role in one branch (by id) holds, where it is not `held`.
    heldByBranch: {} as Record<string, string[]>,
    // The uploads the API holds, by id.
    uploads: new Map<string, { mime: string; size: number }>(),
  };
  const calls: Call[] = [];
  const overrides = new Map<string, Handler>();
  const holds = new Map<string, Promise<void>>();
  // Holds that apply only to the calls `when` accepts (see `hold`).
  const heldWhen: {
    key: string;
    when: (call: Call) => boolean;
    promise: Promise<void>;
  }[] = [];

  const me = (): Me => ({
    ...user,
    name: state.name,
    locale: state.locale,
    branches: state.branches,
  });
  const csrfOk = (call: Call) => call.headers.get("X-CSRF-Token") === csrf;

  const routes: Record<string, Handler> = {
    "POST /api/v1/auth/login": (call) => {
      const body = call.body as { email?: string; password?: string };
      if (body.email !== user.email || body.password !== password) {
        return apiError(401, "invalid email or password");
      }
      state.signedIn = true;
      return json(200, { data: me() });
    },
    "GET /api/v1/auth/me": () =>
      state.signedIn
        ? json(200, { data: { ...me(), csrf_token: csrf } })
        : apiError(401, "unauthorized"),
    // As the real API: the CSRF header is needed when a session is presented.
    "POST /api/v1/auth/logout": (call) => {
      if (state.signedIn && !csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      state.signedIn = false;
      return empty();
    },
    "PATCH /api/v1/auth/me": (call) => {
      if (!state.signedIn) {
        return apiError(401, "unauthorized");
      }
      if (!csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      const body = call.body as { name?: string; locale?: "th" | "en" };
      state.name = body.name ?? state.name;
      state.locale = body.locale ?? state.locale;
      return json(200, { data: me() });
    },
    "POST /api/v1/auth/password": (call) => {
      if (!state.signedIn) {
        return apiError(401, "unauthorized");
      }
      if (!csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      const body = call.body as { current_password?: string };
      return body.current_password === password
        ? empty()
        : apiError(422, "validation failed", {
            current_password: ["is incorrect"],
          });
    },
    "POST /api/v1/auth/password/forgot": () => empty(),
    "POST /api/v1/auth/password/reset": () => empty(),
  };

  // The suppliers endpoints as the API serves them (apps/api/internal/suppliers):
  // page mode with `contains` on name and the sortable fields, `ids`, the
  // version check and the in-use refusal.
  const suppliersApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/suppliers(?:\/([^/]+))?$/.exec(url.pathname);
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const id = match[1];
    const found = state.suppliers.find((row) => row.id === id);
    const now = new Date().toISOString();

    if (id === undefined && call.method === "GET") {
      const ids = url.searchParams.get("ids");
      if (ids !== null) {
        const wanted = ids.split(",");
        return json(200, {
          data: state.suppliers.filter((row) => wanted.includes(row.id)),
        });
      }
      let rows = [...state.suppliers];
      const filters = JSON.parse(url.searchParams.get("filters") ?? "[]") as {
        field: string;
        operator: string;
        value: string;
      }[];
      for (const filter of filters) {
        if (filter.field !== "name" || filter.operator !== "contains") {
          return apiError(422, "Validation failed", {
            filters: ["unknown field"],
          });
        }
        rows = rows.filter((row) =>
          row.name.toLowerCase().includes(filter.value.toLowerCase()),
        );
      }
      const sorts = (url.searchParams.get("sort") ?? "name").split(",");
      // Only these are sortable; `phone` is filterable but not sortable.
      const sortable = ["name", "email", "created_at", "updated_at"];
      if (sorts.some((sort) => !sortable.includes(sort.replace(/^-/, "")))) {
        return apiError(422, "Validation failed", { sort: ["unknown field"] });
      }
      rows.sort((a, b) => {
        for (const sort of sorts) {
          const desc = sort.startsWith("-");
          const key = (desc ? sort.slice(1) : sort) as
            "name" | "email" | "updated_at" | "created_at";
          const result = (a[key] ?? "").localeCompare(b[key] ?? "");
          if (result !== 0) {
            return desc ? -result : result;
          }
        }
        return a.id.localeCompare(b.id);
      });
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json(200, {
        data: rows.slice((page - 1) * perPage, page * perPage),
        total: rows.length,
      });
    }

    if (id === undefined && call.method === "POST") {
      const { errors, values } = checkSupplierBody(
        (call.body ?? {}) as Record<string, unknown>,
        false,
      );
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const row: Supplier = {
        id: `0194a8f0-0000-7000-8000-0000000000${(state.suppliers.length + 10).toString(16)}`,
        name: values.name!,
        phone: values.phone ?? null,
        email: values.email ?? null,
        version: 1,
        created_at: now,
        updated_at: now,
      };
      state.suppliers.push(row);
      return json(201, { data: row });
    }

    if (id !== undefined && call.method === "GET") {
      return found ? json(200, { data: found }) : apiError(404, "not found");
    }

    if (id !== undefined && call.method === "PATCH") {
      // As the API: the body is validated before the version and the
      // existence are looked at.
      const body = (call.body ?? {}) as Record<string, unknown>;
      const { errors, values } = checkSupplierBody(body, true);
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      Object.assign(found, values);
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: found });
    }

    if (id !== undefined && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.id === usedSupplierId) {
        return apiError(409, "record is in use");
      }
      state.suppliers = state.suppliers.filter((row) => row.id !== id);
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
  };

  // The roles endpoints as the API serves them (apps/api/internal/roles): the
  // catalogue, page mode with `contains` on name, the version check, the
  // escalation rule (a permission added to a role must be one the user holds),
  // the lockout rule for the owner role and the in-use refusal.
  const rolesApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    if (url.pathname === "/api/v1/permissions") {
      if (!state.signedIn) {
        return apiError(401, "authentication required");
      }
      return call.method === "GET"
        ? json(200, { data: catalogue })
        : apiError(405, "method not allowed");
    }
    if (url.pathname === "/api/v1/auth/permissions") {
      if (!state.signedIn) {
        return apiError(401, "unauthorized");
      }
      const branchId = call.headers.get("X-Branch-Id") ?? "";
      return json(200, {
        data: {
          branch_id: branchId,
          role: "owner",
          // The role in the branch asked for, else what is held everywhere.
          permissions: [...(state.heldByBranch[branchId] ?? state.held)].sort(),
          global_permissions: [...state.held].sort(),
        },
      });
    }
    const match = /^\/api\/v1\/roles(?:\/([^/]+))?$/.exec(url.pathname);
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const id = match[1];
    const found = state.roles.find((row) => row.id === id);
    const now = new Date().toISOString();
    const sorted = (list: string[]) => [...new Set(list)].sort();

    const check = (
      body: Record<string, unknown>,
      partial: boolean,
    ): Record<string, string[]> => {
      const errors: Record<string, string[]> = {};
      if (!partial || "name" in body) {
        const name =
          typeof body["name"] === "string" ? body["name"].trim() : "";
        if (name === "") {
          errors["name"] = ["is required"];
        } else if ([...name].length > 60) {
          errors["name"] = ["must be at most 60 characters"];
        } else if (state.roles.some((r) => r.name === name && r.id !== id)) {
          errors["name"] = ["already exists"];
        }
      }
      const perms = body["permissions"];
      if (Array.isArray(perms)) {
        if (perms.some((p) => !allPermissions.includes(p as string))) {
          errors["permissions"] = ["contains an unknown permission"];
        }
      }
      return errors;
    };
    // The escalation and lockout rules, checked against what the write would
    // store.
    const refuse = (
      next: string[],
      before: string[],
      roleId?: string,
    ): Response | undefined => {
      // Nobody adds or removes a permission they do not hold.
      const changed = [
        ...next.filter((p) => !before.includes(p)),
        ...before.filter((p) => !next.includes(p)),
      ];
      if (changed.some((p) => !state.held.includes(p))) {
        return apiError(422, "Validation failed", {
          permissions: ["contains a permission you do not hold"],
        });
      }
      if (
        roleId === role.owner &&
        !(next.includes("roles:edit") && next.includes("staff:edit"))
      ) {
        return apiError(422, "Validation failed", {
          permissions: ["would leave nobody able to manage roles and staff"],
        });
      }
      return undefined;
    };

    if (id === undefined && call.method === "GET") {
      const ids = url.searchParams.get("ids");
      if (ids !== null) {
        const wanted = ids.split(",");
        return json(200, {
          data: state.roles.filter((row) => wanted.includes(row.id)),
        });
      }
      let rows = [...state.roles];
      const filters = JSON.parse(url.searchParams.get("filters") ?? "[]") as {
        field: string;
        operator: string;
        value: string;
      }[];
      for (const filter of filters) {
        if (filter.field !== "name" || filter.operator !== "contains") {
          return apiError(422, "Validation failed", {
            filters: ["unknown field"],
          });
        }
        rows = rows.filter((row) =>
          row.name.toLowerCase().includes(filter.value.toLowerCase()),
        );
      }
      const sorts = (url.searchParams.get("sort") ?? "name").split(",");
      if (
        sorts.some(
          (sort) => !["name", "updated_at"].includes(sort.replace(/^-/, "")),
        )
      ) {
        return apiError(422, "Validation failed", { sort: ["unknown field"] });
      }
      rows.sort((a, b) => {
        for (const sort of sorts) {
          const desc = sort.startsWith("-");
          const key = (desc ? sort.slice(1) : sort) as "name" | "updated_at";
          const result = a[key].localeCompare(b[key]);
          if (result !== 0) {
            return desc ? -result : result;
          }
        }
        return a.id.localeCompare(b.id);
      });
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json(200, {
        data: rows.slice((page - 1) * perPage, page * perPage),
        total: rows.length,
      });
    }

    if (id === undefined && call.method === "POST") {
      const body = (call.body ?? {}) as Record<string, unknown>;
      const errors = check(body, false);
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const permissions = sorted((body["permissions"] ?? []) as string[]);
      const refused = refuse(permissions, []);
      if (refused) {
        return refused;
      }
      const row: Role = {
        id: `0194a8f0-0000-7000-8000-0000000000${(state.roles.length + 0xd0).toString(16)}`,
        name: (body["name"] as string).trim(),
        permissions,
        staff_count: 0,
        version: 1,
        created_at: now,
        updated_at: now,
      };
      state.roles.push(row);
      return json(201, { data: row });
    }

    if (id !== undefined && call.method === "GET") {
      return found ? json(200, { data: found }) : apiError(404, "not found");
    }

    if (id !== undefined && call.method === "PATCH") {
      const body = (call.body ?? {}) as Record<string, unknown>;
      const errors = check(body, true);
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      if (Array.isArray(body["permissions"])) {
        const next = sorted(body["permissions"] as string[]);
        const refused = refuse(next, found.permissions, found.id);
        if (refused) {
          return refused;
        }
        found.permissions = next;
      }
      if (typeof body["name"] === "string") {
        found.name = body["name"].trim();
      }
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: found });
    }

    if (id !== undefined && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.staff_count > 0) {
        return apiError(409, "role is assigned to staff");
      }
      if (state.openInvitationRoles.includes(found.id)) {
        return apiError(409, "role has an open invitation");
      }
      if (found.permissions.some((p) => !state.held.includes(p))) {
        return apiError(422, "Validation failed", {
          permissions: ["contains a permission you do not hold"],
        });
      }
      state.roles = state.roles.filter((row) => row.id !== id);
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
  };

  // The stock endpoints as the API serves them (apps/api/internal/stock):
  // tenant-scoped, so the header is checked first, as the middleware does (400
  // when it is missing or malformed, the same 403 for a branch the user is not
  // in), and another branch's level is a 404. Page mode with `or` groups of
  // `contains`, the sortable fields and `ids`.
  const stockApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/stock-levels(?:\/([^/]+))?$/.exec(url.pathname);
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    const header = call.headers.get("X-Branch-Id");
    if (header === null || header === "") {
      return apiError(400, "X-Branch-Id header is required");
    }
    if (!/^[0-9a-f-]{36}$/.test(header)) {
      return apiError(400, "X-Branch-Id header is not valid");
    }
    if (!state.branches.some((b) => b.id === header)) {
      return apiError(403, "no access to this branch");
    }
    if (call.method !== "GET") {
      return apiError(405, "method not allowed");
    }
    const own = state.stock.filter((row) => row.branch_id === header);
    const present = (row: StockRow): StockLevel => {
      const level: Partial<StockRow> = { ...row };
      delete level.branch_id;
      return level as StockLevel;
    };
    const id = match[1];
    if (id !== undefined) {
      const found = own.find((row) => row.id === id);
      return found
        ? json(200, { data: present(found) })
        : apiError(404, "not found");
    }
    const ids = url.searchParams.get("ids");
    if (ids !== null) {
      const wanted = ids.split(",");
      return json(200, {
        data: own.filter((row) => wanted.includes(row.id)).map(present),
      });
    }
    const valueOf = (row: StockRow, field: string): string | number => {
      switch (field) {
        case "variant.id":
          return row.variant.id;
        case "variant.sku":
          return row.variant.sku;
        case "variant.name":
          return row.variant.name;
        case "product.name":
          return row.product.name;
        case "on_hand":
          return row.on_hand;
        case "reserved":
          return row.reserved;
        case "updated_at":
          return row.updated_at;
        default:
          throw new Error(field);
      }
    };
    type Cond = {
      field?: string;
      operator: string;
      value: unknown;
    };
    const matches = (row: StockRow, cond: Cond): boolean => {
      if (cond.operator === "or" || cond.operator === "and") {
        const parts = cond.value as Cond[];
        return cond.operator === "or"
          ? parts.some((part) => matches(row, part))
          : parts.every((part) => matches(row, part));
      }
      if (cond.field === "variant.id") {
        // Only `eq`, as the API allows.
        if (cond.operator !== "eq") {
          throw new Error(cond.operator);
        }
        return row.variant.id === cond.value;
      }
      return String(valueOf(row, cond.field ?? ""))
        .toLowerCase()
        .includes(String(cond.value).toLowerCase());
    };
    let rows = [...own];
    try {
      const filters = JSON.parse(
        url.searchParams.get("filters") ?? "[]",
      ) as Cond[];
      rows = rows.filter((row) => filters.every((cond) => matches(row, cond)));
      const sorts = (url.searchParams.get("sort") ?? "variant.sku").split(",");
      rows.sort((a, b) => {
        for (const sort of sorts) {
          const desc = sort.startsWith("-");
          const field = desc ? sort.slice(1) : sort;
          const x = valueOf(a, field);
          const y = valueOf(b, field);
          const result =
            typeof x === "number" && typeof y === "number"
              ? x - y
              : String(x).localeCompare(String(y));
          if (result !== 0) {
            return desc ? -result : result;
          }
        }
        return a.id.localeCompare(b.id);
      });
    } catch {
      return apiError(422, "Validation failed", { filters: ["unknown field"] });
    }
    const perPage = Number(url.searchParams.get("per_page") ?? 20);
    const page = Number(url.searchParams.get("page") ?? 1);
    return json(200, {
      data: rows.slice((page - 1) * perPage, page * perPage).map(present),
      total: rows.length,
    });
  };

  // The movements list and the adjustments endpoint as the API serves them
  // (apps/api/internal/stock): tenant-scoped like the levels, the ledger in
  // cursor mode only (newest id first, `cursor=` is the first page, `sort` and
  // `page` are a 422), filters `variant.id` (eq), `variant.sku` and
  // `product.name` (contains, in `or` groups), `reason` (in); an adjustment
  // with the API's refusals, which write a movement and move the level.
  const ledgerApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const adjusting = url.pathname === "/api/v1/stock-adjustments";
    if (!adjusting && url.pathname !== "/api/v1/stock-movements") {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    const header = call.headers.get("X-Branch-Id");
    if (header === null || header === "") {
      return apiError(400, "X-Branch-Id header is required");
    }
    if (!/^[0-9a-f-]{36}$/.test(header)) {
      return apiError(400, "X-Branch-Id header is not valid");
    }
    if (!state.branches.some((b) => b.id === header)) {
      return apiError(403, "no access to this branch");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const presentMovement = (row: MovementRow): StockMovement => {
      const movement: Partial<MovementRow> = { ...row };
      delete movement.branch_id;
      return movement as StockMovement;
    };

    if (adjusting) {
      if (call.method !== "POST") {
        return apiError(405, "method not allowed");
      }
      if (
        !(state.heldByBranch[header] ?? state.held).includes("stock:adjust")
      ) {
        return apiError(403, "forbidden");
      }
      const body = (call.body ?? {}) as {
        variant_id?: string;
        delta?: number;
        note?: string;
      };
      const errors: Record<string, string[]> = {};
      const note = (body.note ?? "").trim();
      if (typeof body.delta !== "number" || !Number.isInteger(body.delta)) {
        errors["delta"] = ["is required"];
      } else if (body.delta === 0) {
        errors["delta"] = ["must not be zero"];
      } else if (Math.abs(body.delta) > 1_000_000) {
        errors["delta"] = ["is too large"];
      }
      if (note === "") {
        errors["note"] = ["is required"];
      } else if ([...note].length > 500) {
        errors["note"] = ["must be at most 500 characters"];
      }
      const known = state.stock.find((r) => r.variant.id === body.variant_id);
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!known) {
        return apiError(422, "Validation failed", {
          variant_id: ["does not exist"],
        });
      }
      const delta = body.delta as number;
      let level = state.stock.find(
        (r) => r.branch_id === header && r.variant.id === body.variant_id,
      );
      if (!level) {
        level = {
          ...known,
          id: `0194a8f0-0000-7000-8000-0000000009${state.stock.length.toString(16).padStart(2, "0")}`,
          branch_id: header,
          on_hand: 0,
          reserved: 0,
          available: 0,
        };
        state.stock.push(level);
      }
      const next = level.on_hand + delta;
      const refuse = (message: string) =>
        apiError(422, "Validation failed", { delta: [message] });
      if (next < 0) {
        return refuse("would make stock negative");
      }
      if (next < level.reserved) {
        return refuse("would go below reserved stock");
      }
      if (next > 2_147_483_647) {
        return refuse("would make stock too large");
      }
      const now = new Date().toISOString();
      level.on_hand = next;
      level.available = next - level.reserved;
      level.version += 1;
      level.updated_at = now;
      state.movementSeq += 1;
      const movement: MovementRow = {
        id: movementId(state.movementSeq),
        branch_id: header,
        created_at: now,
        variant: level.variant,
        product: level.product,
        delta,
        reason: "adjustment",
        order_id: null,
        purchase_order_id: null,
        staff: { id: user.id, name: state.name },
        note,
      };
      state.movements.push(movement);
      const shown: Partial<StockRow> = { ...level };
      delete shown.branch_id;
      return json(201, {
        data: {
          movement: presentMovement(movement),
          level: shown as StockLevel,
        },
      });
    }

    if (call.method !== "GET") {
      return apiError(405, "method not allowed");
    }
    const params = url.searchParams;
    if (!params.has("cursor")) {
      return apiError(422, "Validation failed", { cursor: ["is required"] });
    }
    if (params.has("sort") || params.has("page")) {
      return apiError(422, "Validation failed", { cursor: ["unknown field"] });
    }
    type Cond = { field?: string; operator: string; value: unknown };
    const matches = (row: MovementRow, cond: Cond): boolean => {
      if (cond.operator === "or" || cond.operator === "and") {
        const parts = cond.value as Cond[];
        return cond.operator === "or"
          ? parts.some((part) => matches(row, part))
          : parts.every((part) => matches(row, part));
      }
      const text = (value: string) =>
        value.toLowerCase().includes(String(cond.value).toLowerCase());
      switch (cond.field) {
        case "variant.id":
          return row.variant.id === cond.value;
        case "variant.sku":
          return text(row.variant.sku);
        case "product.name":
          return text(row.product.name);
        case "reason":
          return (cond.value as string[]).includes(row.reason);
        default:
          throw new Error(String(cond.field));
      }
    };
    let rows = state.movements.filter((row) => row.branch_id === header);
    try {
      const filters = JSON.parse(params.get("filters") ?? "[]") as Cond[];
      rows = rows.filter((row) => filters.every((cond) => matches(row, cond)));
    } catch {
      return apiError(422, "Validation failed", { filters: ["unknown field"] });
    }
    rows.sort((a, b) => b.id.localeCompare(a.id));
    const cursor = params.get("cursor") ?? "";
    if (cursor !== "") {
      if (!cursor.startsWith("after:")) {
        return apiError(422, "Validation failed", { cursor: ["is invalid"] });
      }
      const after = cursor.slice("after:".length);
      rows = rows.filter((row) => row.id.localeCompare(after) < 0);
    }
    const perPage = Number(params.get("per_page") ?? 20);
    const page = rows.slice(0, perPage);
    return json(200, {
      data: page.map(presentMovement),
      next_cursor:
        rows.length > perPage ? `after:${page[page.length - 1]!.id}` : null,
    });
  };

  // The categories endpoints as the API serves them
  // (apps/api/internal/categories): the nested tree with product counts, create
  // under a parent at most 3 levels deep, a versioned rename that takes the
  // name only, a versioned move that numbers both sibling lists from 0 again
  // and refuses a cycle or a fifth level, and a delete that refuses a category
  // with subcategories or products.
  const categoriesApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/categories(?:\/([^/]+))?(?:\/(move))?$/.exec(
      url.pathname,
    );
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const [, segment, action] = match;
    const rows = state.categories;
    const now = new Date().toISOString();
    const body = (call.body ?? {}) as Record<string, unknown>;
    const siblings = (parent: string | null) =>
      rows
        .filter((row) => row.parent_id === parent)
        .sort(
          (a, b) => a.position - b.position || a.name.localeCompare(b.name),
        );
    const renumber = (parent: string | null) =>
      siblings(parent).forEach((row, i) => (row.position = i));
    // 1 for a root.
    const depth = (id: string | null): number => {
      let n = 0;
      for (
        let row = rows.find((r) => r.id === id);
        row;
        row = rows.find((r) => r.id === row!.parent_id)
      ) {
        n += 1;
      }
      return n;
    };
    const height = (id: string): number =>
      1 +
      Math.max(
        0,
        ...rows.filter((r) => r.parent_id === id).map((r) => height(r.id)),
      );
    const under = (id: string, ancestor: string): boolean => {
      for (
        let row = rows.find((r) => r.id === id);
        row;
        row = rows.find((r) => r.id === row!.parent_id)
      ) {
        if (row.id === ancestor) {
          return true;
        }
      }
      return false;
    };
    const unknown = (allowed: string[]) =>
      Object.keys(body).some((key) => !allowed.includes(key));
    const uuid =
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
    const checkName = (raw: unknown, errors: Record<string, string[]>) => {
      const name = typeof raw === "string" ? raw.trim() : "";
      if (controlCharacter.test(name)) {
        errors["name"] = ["contains an invalid character"];
      } else if (name === "") {
        errors["name"] = ["is required"];
      } else if ([...name].length > 100) {
        errors["name"] = ["must be at most 100 characters"];
      }
      return name;
    };

    if (segment === "tree" && call.method === "GET") {
      const build = (parent: string | null): CategoryNode[] =>
        siblings(parent).map((row) => ({
          id: row.id,
          name: row.name,
          parent_id: row.parent_id,
          position: row.position,
          version: row.version,
          product_count: state.productCounts[row.id] ?? 0,
          children: build(row.id),
        }));
      return json(200, { data: build(null) });
    }

    if (segment === undefined && call.method === "POST") {
      if (unknown(["name", "parent_id"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      const name = checkName(body["name"], errors);
      const rawParent = body["parent_id"] ?? null;
      const parent = typeof rawParent === "string" ? rawParent : null;
      if (rawParent !== null && (parent === null || !uuid.test(parent))) {
        errors["parent_id"] = ["must be a valid id"];
      } else if (parent !== null && !rows.some((r) => r.id === parent)) {
        errors["parent_id"] = ["does not exist"];
      } else if (parent !== null && depth(parent) >= 4) {
        errors["parent_id"] = ["would nest categories more than 4 levels deep"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const row: Category = {
        id: `0194a8f0-0000-7000-8000-0000000000d${rows.length.toString(16)}`,
        name,
        parent_id: parent,
        position: siblings(parent).length,
        version: 1,
        created_at: now,
        updated_at: now,
      };
      rows.push(row);
      return json(201, { data: row });
    }

    const found = rows.find((row) => row.id === segment);

    if (segment !== undefined && !action && call.method === "GET") {
      return found ? json(200, { data: found }) : apiError(404, "not found");
    }

    if (segment !== undefined && !action && call.method === "PATCH") {
      if (unknown(["name", "version"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      const name = checkName(body["name"], errors);
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      found.name = name;
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: found });
    }

    if (segment !== undefined && action === "move" && call.method === "POST") {
      if (unknown(["parent_id", "position", "version"])) {
        return apiError(400, "invalid request body");
      }
      const errors: Record<string, string[]> = {};
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      if (!("parent_id" in body)) {
        errors["parent_id"] = ["is required"];
      }
      const position = body["position"];
      if (typeof position !== "number" || !Number.isInteger(position)) {
        errors["position"] = ["is required"];
      } else if (position < 0) {
        errors["position"] = ["must be 0 or more"];
      }
      const parent = (body["parent_id"] ?? null) as string | null;
      if (
        parent !== null &&
        (typeof parent !== "string" || !uuid.test(parent))
      ) {
        errors["parent_id"] = ["must be a valid id"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      if (!found) {
        return apiError(404, "not found");
      }
      if (parent !== null) {
        if (!rows.some((r) => r.id === parent)) {
          return apiError(422, "Validation failed", {
            parent_id: ["does not exist"],
          });
        }
        if (under(parent, found.id)) {
          return apiError(422, "Validation failed", {
            parent_id: [
              "cannot be the category itself or one of its descendants",
            ],
          });
        }
        if (depth(parent) + height(found.id) > 4) {
          return apiError(422, "Validation failed", {
            parent_id: ["would nest categories more than 4 levels deep"],
          });
        }
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      const before = found.parent_id;
      const rest = siblings(parent).filter((row) => row.id !== found.id);
      rest.splice(Math.min(position as number, rest.length), 0, found);
      found.parent_id = parent;
      found.version += 1;
      found.updated_at = now;
      rest.forEach((row, i) => (row.position = i));
      if (before !== parent) {
        renumber(before);
      }
      return json(200, { data: found });
    }

    if (segment !== undefined && !action && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (
        rows.some((row) => row.parent_id === found.id) ||
        (state.productCounts[found.id] ?? 0) > 0
      ) {
        return apiError(409, "record is in use");
      }
      rows.splice(rows.indexOf(found), 1);
      renumber(found.parent_id);
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
  };

  // The uploads endpoints as the API serves them (apps/api/internal/uploads):
  // a multipart `file` part becomes an upload, and its content can be read
  // back. The real API decides the type from the bytes; the fake has only the
  // part's declared type, so a test names the type it wants to be found.
  const uploadsApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/uploads(?:\/([^/]+)\/content)?$/.exec(
      url.pathname,
    );
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (match[1] === undefined) {
      if (call.method !== "POST") {
        return apiError(405, "method not allowed");
      }
      if (!csrfOk(call)) {
        return apiError(403, "invalid csrf token");
      }
      const file =
        call.body instanceof FormData ? call.body.get("file") : undefined;
      if (!(file instanceof Blob) || file.size === 0) {
        return apiError(422, "Validation failed", { file: ["is required"] });
      }
      if (file.size > 5 * 1024 * 1024) {
        return apiError(422, "Validation failed", { file: ["is too large"] });
      }
      if (!["image/jpeg", "image/png", "image/webp"].includes(file.type)) {
        return apiError(422, "Validation failed", {
          file: ["must be a JPEG, PNG or WebP image"],
        });
      }
      const id = `0194a8f0-0000-7000-8000-0000000004${(state.uploads.size + 1).toString(16).padStart(2, "0")}`;
      state.uploads.set(id, { mime: file.type, size: file.size });
      return json(201, {
        data: {
          id,
          mime: file.type,
          size: file.size,
          url: `/api/v1/uploads/${id}/content`,
          created_at: new Date().toISOString(),
        },
      });
    }
    if (call.method !== "GET") {
      return apiError(405, "method not allowed");
    }
    const upload = state.uploads.get(match[1]);
    return upload
      ? new Response(new Uint8Array([0]), {
          status: 200,
          headers: { "Content-Type": upload.mime },
        })
      : apiError(404, "not found");
  };

  // The bulk routes of the products (apps/api/internal/products/bulk.go): at
  // most 500 entries, all-or-nothing, errors keyed by position (`items.<i>.<f>`,
  // `ids.<i>`), the same rules as the single routes, and no version.
  // As the API: without `products:view_cost` the key is absent from every
  // product, and a body that has the key is refused.
  const mayCost = () => state.held.includes("products:view_cost");
  const withoutCost = (row: Product): Product => {
    if (mayCost()) {
      return row;
    }
    const rest = { ...row };
    delete rest.cost_price;
    return rest;
  };
  const refuseCost = (errors: Record<string, string[]>, path: string) => {
    if (!mayCost()) {
      errors[path] = ["is not allowed"];
    }
  };

  const bulkApi = async (call: Call): Promise<Response> => {
    const body = (call.body ?? {}) as Record<string, unknown>;
    const refuse = (errors: Record<string, string[]>) =>
      apiError(422, "Validation failed", errors);
    const uuid =
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
    const list = (key: "items" | "ids"): unknown[] | Response => {
      const given = body[key];
      if (!Array.isArray(given) || given.length === 0) {
        return refuse({ [key]: ["is required"] });
      }
      return given.length > 500
        ? refuse({ [key]: ["must have at most 500 items"] })
        : given;
    };
    const present = (row: Product): Product =>
      withoutCost({
        ...row,
        category: {
          id: row.category.id,
          name:
            state.categories.find((item) => item.id === row.category.id)
              ?.name ?? "",
        },
        variant_count: row.variants.length,
        variants: [...row.variants].sort((a, b) => a.sku.localeCompare(b.sku)),
      });

    if (call.method === "POST") {
      const items = list("items");
      if (items instanceof Response) {
        return items;
      }
      const before = state.products.length;
      const created: Product[] = [];
      const errors: Record<string, string[]> = {};
      for (const [i, item] of items.entries()) {
        // The same rules as the single route: it is asked to create the item.
        const answer = await productsApi({
          ...call,
          path: "/api/v1/products",
          body: item,
        });
        const parsed = (await answer?.json()) as {
          data?: Product;
          errors?: Record<string, string[]>;
        };
        if (answer?.status === 201 && parsed.data) {
          created.push(parsed.data);
          continue;
        }
        for (const [field, messages] of Object.entries(parsed.errors ?? {})) {
          errors[`items.${i}.${field}`] = messages;
        }
      }
      if (Object.keys(errors).length > 0) {
        state.products.length = before; // all or nothing
        return refuse(errors);
      }
      return json(201, { data: created });
    }

    const ids = list("ids");
    if (ids instanceof Response) {
      return ids;
    }
    const errors: Record<string, string[]> = {};
    const seen = new Set<string>();
    ids.forEach((raw, i) => {
      if (typeof raw !== "string" || !uuid.test(raw)) {
        errors[`ids.${i}`] = ["is not valid"];
      } else if (seen.has(raw)) {
        errors[`ids.${i}`] = ["is repeated"];
      } else {
        seen.add(raw);
      }
    });
    const wanted = ids as string[];

    if (call.method === "PATCH") {
      const variables = (body["variables"] ?? {}) as Record<string, unknown>;
      const maxMoney = 99_999_999_999;
      let status: string | undefined;
      let price: number | undefined;
      let hundredths: bigint | undefined;
      if (Object.keys(variables).length === 0) {
        errors["variables"] = ["is required"];
      }
      if ("status" in variables) {
        if (
          !["draft", "active", "archived"].includes(String(variables["status"]))
        ) {
          errors["variables.status"] = ["must be draft, active or archived"];
        } else {
          status = String(variables["status"]);
        }
      }
      if ("price" in variables) {
        const given = variables["price"];
        if (
          typeof given !== "number" ||
          !Number.isInteger(given) ||
          given < 0
        ) {
          errors["variables.price"] = ["must be 0 or more"];
        } else if (given > maxMoney) {
          errors["variables.price"] = ["is too large"];
        } else {
          price = given;
        }
      }
      if ("price_percent" in variables) {
        const given = variables["price_percent"];
        if ("price" in variables) {
          errors["variables.price_percent"] = ["cannot be combined with price"];
        } else if (
          typeof given !== "number" ||
          !/^-?\d+(\.\d{1,2})?$/.test(String(given))
        ) {
          errors["variables.price_percent"] = [
            "must be a number with at most two decimals",
          ];
        } else if (given < -99 || given > 1000) {
          errors["variables.price_percent"] = ["must be between -99 and 1000"];
        } else {
          hundredths = BigInt(Math.round(given * 100));
        }
      }
      if (Object.keys(errors).length > 0) {
        return refuse(errors);
      }
      const targets = wanted.map((id) =>
        state.products.find((row) => row.id === id),
      );
      // Halves go away from zero: prices are never negative, so up.
      const priceOf = (row: Product) =>
        price ??
        (hundredths === undefined
          ? row.price
          : Number(
              (BigInt(row.price) * (10000n + hundredths) + 5000n) / 10000n,
            ));
      targets.forEach((row, i) => {
        if (!row) {
          errors[`ids.${i}`] = ["does not exist"];
        } else if (priceOf(row) > maxMoney) {
          errors[`ids.${i}`] = ["price is too large"];
        } else if (row.variants.some((v) => priceOf(row) + v.price_delta < 0)) {
          errors[`ids.${i}`] = ["would make a variant price negative"];
        }
      });
      if (Object.keys(errors).length > 0) {
        return refuse(errors);
      }
      const now = new Date().toISOString();
      const done = targets.map((row) => {
        const changed = row!;
        changed.price = priceOf(changed);
        changed.status = (status ?? changed.status) as Product["status"];
        changed.version += 1;
        changed.updated_at = now;
        return present(changed);
      });
      return json(200, { data: done });
    }

    if (call.method === "DELETE") {
      if (Object.keys(errors).length > 0) {
        return refuse(errors);
      }
      const targets = wanted.map((id) =>
        state.products.find((row) => row.id === id),
      );
      targets.forEach((row, i) => {
        if (!row) {
          errors[`ids.${i}`] = ["does not exist"];
        } else if (row.status !== "draft") {
          errors[`ids.${i}`] = ["is not a draft"];
        } else if (row.variants.some((v) => state.variantsInUse.has(v.id))) {
          errors[`ids.${i}`] = ["has stock or order history"];
        }
      });
      if (Object.keys(errors).length > 0) {
        return refuse(errors);
      }
      const gone = new Set(wanted);
      state.products = state.products.filter((row) => !gone.has(row.id));
      return json(200, { data: targets.map((row) => present(row!)) });
    }
    return apiError(405, "method not allowed");
  };

  // The products endpoints as the API serves them (apps/api/internal/products):
  // list with the filters and sorts the screen uses, `ids`, a single product
  // with its variants, create and a partial versioned update with the same
  // validation and messages, variants as the complete new set, the in-use
  // refusal for a variant with history, and a delete of drafts only.
  const productsApi = (
    call: Call,
  ): Response | Promise<Response> | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const match = /^\/api\/v1\/products(?:\/([^/]+))?$/.exec(url.pathname);
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const id = match[1];
    const rows = state.products;
    const found = rows.find((row) => row.id === id);
    if (id === "bulk") {
      return bulkApi(call);
    }
    const now = new Date().toISOString();
    const categoryName = (categoryId: string) =>
      state.categories.find((row) => row.id === categoryId)?.name ?? "";
    // A product as the API writes it, with its category's name.
    const present = (row: Product): Product =>
      withoutCost({
        ...row,
        image: row.image,
        category: { id: row.category.id, name: categoryName(row.category.id) },
        variant_count: row.variants.length,
        variants: [...row.variants].sort((a, b) => a.sku.localeCompare(b.sku)),
      });
    const listItem = (row: Product): ProductListItem => {
      const rest: Partial<Product> = present(row);
      delete rest.variants;
      return rest as ProductListItem;
    };
    const uuid =
      /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
    const maxMoney = 99_999_999_999;
    // `image_upload_id` of a body: the image it names, `null` for none, and
    // an error the way the API words it.
    const imageOf = (
      value: unknown,
      errors: Record<string, string[]>,
    ): Product["image"] | undefined => {
      if (value === null || value === undefined) {
        return null;
      }
      if (typeof value !== "string" || !uuid.test(value)) {
        errors["image_upload_id"] = ["is not valid"];
        return undefined;
      }
      if (!state.uploads.has(value)) {
        errors["image_upload_id"] = ["does not exist"];
        return undefined;
      }
      return { id: value, url: `/api/v1/uploads/${value}/content` };
    };

    type Condition = { field: string; operator: string; value: unknown };
    type Group = { operator: string; value: (Condition | Group)[] };
    const text = (row: ProductListItem, field: string): string | number => {
      switch (field) {
        case "category.id":
          return row.category.id;
        case "category.name":
          return row.category.name;
        default:
          return (
            (row as unknown as Record<string, string | number>)[field] ?? ""
          );
      }
    };
    const fields = [
      "sku",
      "name",
      "status",
      "price",
      "cost_price",
      "category.id",
      "category.name",
      "created_at",
      "updated_at",
    ];
    const sortable = fields.filter((field) => field !== "category.id");
    // False when the filter names something the API would refuse.
    const matches = (
      row: ProductListItem,
      filter: Condition | Group,
    ): boolean | undefined => {
      if (filter.operator === "or" || filter.operator === "and") {
        const parts = (filter as Group).value.map((part) => matches(row, part));
        if (parts.includes(undefined)) {
          return undefined;
        }
        return filter.operator === "or"
          ? parts.some(Boolean)
          : parts.every(Boolean);
      }
      const { field, operator, value } = filter as Condition;
      if (!fields.includes(field)) {
        return undefined;
      }
      const cell = text(row, field);
      const list = Array.isArray(value) ? value : [value];
      switch (operator) {
        case "eq":
          return String(cell) === String(value);
        case "in":
          return list.map(String).includes(String(cell));
        case "contains":
          return String(cell)
            .toLowerCase()
            .includes(String(value).toLowerCase());
        case "gte":
          return Number(cell) >= Number(value);
        case "lte":
          return Number(cell) <= Number(value);
        case "between":
          return (
            Number(cell) >= Number(list[0]) && Number(cell) <= Number(list[1])
          );
        default:
          return undefined;
      }
    };

    // The API's checks of a SKU, a name and the amounts (messages included).
    const skuOf = (
      raw: unknown,
      path: string,
      errors: Record<string, string[]>,
    ) => {
      const sku = typeof raw === "string" ? raw.trim() : "";
      const add = (message: string) =>
        (errors[path] = [...(errors[path] ?? []), message]);
      if (sku === "") {
        add("is required");
        return "";
      }
      if ([...sku].length > 64) {
        add("must be at most 64 characters");
      }
      if (!/^[A-Za-z0-9][A-Za-z0-9-]*$/.test(sku)) {
        add("may contain only letters, digits and hyphens");
      }
      return sku.toUpperCase();
    };
    const nameOf = (
      raw: unknown,
      path: string,
      errors: Record<string, string[]>,
    ) => {
      const name = typeof raw === "string" ? raw.trim() : "";
      if (controlCharacter.test(name)) {
        errors[path] = ["contains an invalid character"];
      } else if (name === "") {
        errors[path] = ["is required"];
      } else if ([...name].length > 200) {
        errors[path] = ["must be at most 200 characters"];
      }
      return name;
    };
    const moneyOf = (
      raw: unknown,
      path: string,
      errors: Record<string, string[]>,
    ) => {
      const n = typeof raw === "number" ? raw : 0;
      if (n < 0) {
        errors[path] = ["must be 0 or more"];
      } else if (n > maxMoney) {
        errors[path] = ["is too large"];
      }
      return n;
    };
    type Item = { id?: string; sku: string; name: string; delta: number };
    const itemsOf = (
      raw: unknown,
      errors: Record<string, string[]>,
      allowId: boolean,
    ): Item[] => {
      const list = Array.isArray(raw) ? raw : [];
      if (list.length < 1) {
        errors["variants"] = ["must have at least one variant"];
        return [];
      }
      if (list.length > 50) {
        errors["variants"] = ["must have at most 50 variants"];
        return [];
      }
      const seen = new Set<string>();
      const ids = new Set<string>();
      return list.map((entry, i) => {
        const item = entry as Record<string, unknown>;
        const out: Item = { sku: "", name: "", delta: 0 };
        if (item["id"] !== undefined) {
          const idText = String(item["id"]);
          if (!allowId) {
            errors[`variants.${i}.id`] = [
              "cannot be set when creating a product",
            ];
          } else if (!uuid.test(idText)) {
            errors[`variants.${i}.id`] = ["must be a valid id"];
          } else if (ids.has(idText)) {
            errors[`variants.${i}.id`] = ["is repeated"];
          } else {
            ids.add(idText);
            out.id = idText;
          }
        }
        out.sku = skuOf(item["sku"], `variants.${i}.sku`, errors);
        if (out.sku !== "") {
          if (seen.has(out.sku)) {
            errors[`variants.${i}.sku`] = ["is repeated"];
          }
          seen.add(out.sku);
        }
        out.name = nameOf(item["name"], `variants.${i}.name`, errors);
        const delta =
          typeof item["price_delta"] === "number" ? item["price_delta"] : 0;
        if (Math.abs(delta) > maxMoney) {
          errors[`variants.${i}.price_delta`] = ["is too large"];
        }
        out.delta = delta;
        return out;
      });
    };
    const checkDeltas = (
      price: number,
      items: Item[],
      errors: Record<string, string[]>,
    ) =>
      items.forEach((item, i) => {
        if (Math.abs(item.delta) <= maxMoney && price + item.delta < 0) {
          errors[`variants.${i}.price_delta`] = [
            "would make the variant price negative",
          ];
        }
      });
    const takenSku = (sku: string, except: Product) =>
      rows.some((row) => row !== except && row.sku === sku);
    const takenVariantSku = (sku: string, own: Set<string>) =>
      rows.some((row) =>
        row.variants.some((v) => v.sku === sku && !own.has(v.id)),
      );
    let counter = state.products.length + 1;

    if (id === undefined && call.method === "GET") {
      const ids = url.searchParams.get("ids");
      if (ids !== null) {
        const wanted = ids.split(",");
        return json(200, {
          data: rows.filter((row) => wanted.includes(row.id)).map(listItem),
        });
      }
      let list = rows.map(listItem);
      let filters: (Condition | Group)[];
      try {
        filters = JSON.parse(url.searchParams.get("filters") ?? "[]");
      } catch {
        return apiError(422, "Validation failed", {
          filters: ["is not valid JSON"],
        });
      }
      for (const filter of filters) {
        if (list.some((row) => matches(row, filter) === undefined)) {
          return apiError(422, "Validation failed", {
            filters: ["unknown field"],
          });
        }
        list = list.filter((row) => matches(row, filter));
      }
      const sorts = (url.searchParams.get("sort") ?? "name").split(",");
      if (sorts.some((sort) => !sortable.includes(sort.replace(/^-/, "")))) {
        return apiError(422, "Validation failed", { sort: ["unknown field"] });
      }
      list.sort((a, b) => {
        for (const sort of sorts) {
          const desc = sort.startsWith("-");
          const field = desc ? sort.slice(1) : sort;
          const left = text(a, field);
          const right = text(b, field);
          const result =
            typeof left === "number" && typeof right === "number"
              ? left - right
              : String(left).localeCompare(String(right));
          if (result !== 0) {
            return desc ? -result : result;
          }
        }
        return a.id.localeCompare(b.id);
      });
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json(200, {
        data: list.slice((page - 1) * perPage, page * perPage),
        total: list.length,
      });
    }

    if (id === undefined && call.method === "POST") {
      const body = (call.body ?? {}) as Record<string, unknown>;
      const errors: Record<string, string[]> = {};
      const sku = skuOf(body["sku"], "sku", errors);
      const name = nameOf(body["name"], "name", errors);
      const categoryId =
        typeof body["category_id"] === "string"
          ? body["category_id"].trim()
          : "";
      if (categoryId === "") {
        errors["category_id"] = ["is required"];
      } else if (!uuid.test(categoryId)) {
        errors["category_id"] = ["must be a valid id"];
      } else if (!state.categories.some((row) => row.id === categoryId)) {
        errors["category_id"] = ["does not exist"];
      }
      const status = (body["status"] ?? "draft") as string;
      if (!["draft", "active", "archived"].includes(status)) {
        errors["status"] = ["must be draft, active or archived"];
      }
      if (typeof body["price"] !== "number") {
        errors["price"] = ["is required"];
      }
      const price = moneyOf(body["price"], "price", errors);
      const cost = moneyOf(body["cost_price"] ?? 0, "cost_price", errors);
      if ("cost_price" in body) {
        refuseCost(errors, "cost_price");
      }
      const items = itemsOf(body["variants"], errors, false);
      const image = imageOf(body["image_upload_id"], errors);
      if (
        typeof body["price"] === "number" &&
        price <= maxMoney &&
        price >= 0
      ) {
        checkDeltas(price, items, errors);
      }
      if (sku !== "" && takenSku(sku, undefined as never)) {
        errors["sku"] = ["already exists"];
      }
      items.forEach((item, i) => {
        if (
          item.sku !== "" &&
          takenVariantSku(item.sku, new Set()) &&
          !errors[`variants.${i}.sku`]
        ) {
          errors[`variants.${i}.sku`] = ["already exists"];
        }
      });
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const row: Product = {
        id: `0194a8f0-0000-7000-8000-0000000001${(counter++).toString(16).padStart(2, "0")}`,
        sku,
        name,
        status: status as Product["status"],
        price,
        cost_price: cost,
        category: { id: categoryId, name: "" },
        image: image ?? null,
        variant_count: items.length,
        version: 1,
        created_at: now,
        updated_at: now,
        variants: items.map((item, i) => ({
          id: `0194a8f0-0000-7000-8000-0000000002${(counter * 10 + i).toString(16).padStart(2, "0")}`,
          sku: item.sku,
          name: item.name,
          price_delta: item.delta,
          version: 1,
        })),
      };
      rows.push(row);
      return json(201, { data: present(row) });
    }

    if (id !== undefined && call.method === "GET") {
      return found
        ? json(200, { data: present(found) })
        : apiError(404, "not found");
    }

    if (id !== undefined && call.method === "PATCH") {
      const body = (call.body ?? {}) as Record<string, unknown>;
      const errors: Record<string, string[]> = {};
      if (body["version"] === undefined || body["version"] === null) {
        errors["version"] = ["is required"];
      }
      const changes: Partial<Product> = {};
      if ("sku" in body) {
        const sku = skuOf(body["sku"], "sku", errors);
        if (sku !== "") {
          changes.sku = sku;
        }
      }
      if ("name" in body) {
        const name = nameOf(body["name"], "name", errors);
        if (name !== "") {
          changes.name = name;
        }
      }
      if ("category_id" in body) {
        const raw =
          typeof body["category_id"] === "string" ? body["category_id"] : "";
        if (raw === "") {
          errors["category_id"] = ["is required"];
        } else if (!uuid.test(raw)) {
          errors["category_id"] = ["must be a valid id"];
        } else if (!state.categories.some((row) => row.id === raw)) {
          errors["category_id"] = ["does not exist"];
        } else {
          changes.category = { id: raw, name: "" };
        }
      }
      if ("status" in body) {
        if (!["draft", "active", "archived"].includes(String(body["status"]))) {
          errors["status"] = ["must be draft, active or archived"];
        } else {
          changes.status = body["status"] as Product["status"];
        }
      }
      if ("cost_price" in body) {
        refuseCost(errors, "cost_price");
      }
      for (const field of ["price", "cost_price"] as const) {
        if (field in body && !errors[field]) {
          if (typeof body[field] !== "number") {
            errors[field] = ["is required"];
          } else {
            changes[field] = moneyOf(body[field], field, errors);
          }
        }
      }
      if ("image_upload_id" in body) {
        const image = imageOf(body["image_upload_id"], errors);
        if (image !== undefined) {
          changes.image = image;
        }
      }
      const items =
        "variants" in body
          ? itemsOf(body["variants"], errors, true)
          : undefined;
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      // The versioned update decides first.
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.version !== body["version"]) {
        return apiError(409, "record was changed by someone else");
      }
      const price = changes.price ?? found.price;
      const checks: Record<string, string[]> = {};
      if (items) {
        const own = new Set(found.variants.map((v) => v.id));
        items.forEach((item, i) => {
          if (item.id !== undefined && !own.has(item.id)) {
            checks[`variants.${i}.id`] = ["does not belong to this product"];
          }
        });
        checkDeltas(price, items, checks);
      } else if (
        changes.price !== undefined &&
        found.variants.some((v) => changes.price! + v.price_delta < 0)
      ) {
        checks["price"] = ["would make a variant price negative"];
      }
      if (Object.keys(checks).length > 0) {
        return apiError(422, "Validation failed", checks);
      }
      let variants = found.variants;
      if (items) {
        const kept = new Set(
          items.flatMap((item) => (item.id ? [item.id] : [])),
        );
        if (
          found.variants.some(
            (v) => !kept.has(v.id) && state.variantsInUse.has(v.id),
          )
        ) {
          return apiError(409, "record is in use");
        }
        const next: ProductVariant[] = [];
        items.forEach((item) => {
          const was = found.variants.find((v) => v.id === item.id);
          if (was) {
            const same =
              was.sku === item.sku &&
              was.name === item.name &&
              was.price_delta === item.delta;
            next.push(
              same
                ? was
                : {
                    ...was,
                    sku: item.sku,
                    name: item.name,
                    price_delta: item.delta,
                    version: was.version + 1,
                  },
            );
          } else {
            next.push({
              id: `0194a8f0-0000-7000-8000-0000000003${(counter++).toString(16).padStart(2, "0")}`,
              sku: item.sku,
              name: item.name,
              price_delta: item.delta,
              version: 1,
            });
          }
        });
        const own = new Set(found.variants.map((v) => v.id));
        const collides = next.findIndex(
          (v, i) =>
            takenVariantSku(v.sku, own) ||
            next.some((other, j) => j !== i && other.sku === v.sku),
        );
        if (collides >= 0) {
          return apiError(422, "Validation failed", {
            [`variants.${collides}.sku`]: ["already exists"],
          });
        }
        variants = next;
      }
      if (changes.sku !== undefined && takenSku(changes.sku, found)) {
        return apiError(422, "Validation failed", { sku: ["already exists"] });
      }
      Object.assign(found, changes);
      found.variants = variants;
      found.version += 1;
      found.updated_at = now;
      return json(200, { data: present(found) });
    }

    if (id !== undefined && call.method === "DELETE") {
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.status !== "draft") {
        return apiError(409, "only draft products can be deleted");
      }
      if (found.variants.some((v) => state.variantsInUse.has(v.id))) {
        return apiError(409, "record is in use");
      }
      state.products = rows.filter((row) => row !== found);
      return json(200, { data: present(found) });
    }
    return apiError(405, "method not allowed");
  };

  // The staff, branches and invitations endpoints as the API serves them
  // (apps/api/internal/staff, invitations and auth): page mode with an `or`
  // group of `contains` on name and email and `is_active`, the version check,
  // the rule that nobody changes someone who holds more, the lockout rule, the
  // assignment rules, the throttle of invitations and the two public calls that
  // carry the token in the body.
  const staffApi = (call: Call): Response | undefined => {
    const url = new URL(call.path, "http://fake.test");
    const publicCall = /^\/api\/v1\/auth\/invitations\/(lookup|accept)$/.exec(
      url.pathname,
    );
    if (publicCall) {
      const body = (call.body ?? {}) as Record<string, unknown>;
      const token = typeof body["token"] === "string" ? body["token"] : "";
      const found = state.invitations.find((i) => i.id === state.tokens[token]);
      const live = found?.status === "pending" ? found : undefined;
      if (publicCall[1] === "lookup") {
        if (token === "") {
          return apiError(422, "Validation failed", { token: ["is required"] });
        }
        return live
          ? json(200, {
              data: {
                email: live.email,
                name: live.name,
                branch: { code: live.branch.code, name: live.branch.name },
                role: { name: live.role?.name ?? "" },
                expires_at: live.expires_at,
              },
            })
          : apiError(404, "invitation is not valid");
      }
      if (token === inviteToken.busy) {
        return apiError(503, "server busy", undefined, { "Retry-After": "5" });
      }
      if (!live) {
        return apiError(404, "invitation is not valid");
      }
      const password =
        typeof body["password"] === "string" ? body["password"] : "";
      if (password.length < 10) {
        return apiError(422, "Validation failed", {
          password: ["must be at least 10 characters"],
        });
      }
      if (token === inviteToken.gone) {
        return apiError(409, "invitation is no longer valid");
      }
      state.accepted.push({
        token,
        password,
        ...(typeof body["name"] === "string" ? { name: body["name"] } : {}),
      });
      live.status = "accepted";
      delete state.tokens[token];
      return empty();
    }

    if (url.pathname === "/api/v1/branches" && call.method === "GET") {
      return state.signedIn
        ? json(200, { data: state.branchList })
        : apiError(401, "authentication required");
    }
    const match =
      /^\/api\/v1\/(staff|invitations)(?:\/([^/]+))?(?:\/(branches|resend)(?:\/([^/]+))?)?$/.exec(
        url.pathname,
      );
    if (!match) {
      return undefined;
    }
    if (!state.signedIn) {
      return apiError(401, "authentication required");
    }
    if (call.method !== "GET" && !csrfOk(call)) {
      return apiError(403, "invalid csrf token");
    }
    const [, kind, id, sub, subId] = match;
    const now = new Date().toISOString();
    const problems = (field: string, message: string) =>
      apiError(422, "Validation failed", { [field]: [message] });

    if (kind === "staff") {
      const found = state.staff.find((row) => row.id === id);
      // Each assignment says whether the user may change it, as the API does:
      // not their own, not in a branch where they lack staff:edit, not a
      // member who holds more.
      const present = (row: StaffMember): StaffMember => ({
        ...row,
        branches: row.branches.map((a) => {
          const reason: StaffAssignment["reason"] =
            row.id === user.id
              ? "self"
              : state.noStaffEdit.has(a.branch.id)
                ? "not_in_branch"
                : state.holdsMore.has(row.id)
                  ? "holds_more"
                  : null;
          return { ...a, editable: reason === null, reason };
        }),
      });
      if (sub === "branches") {
        if (!found) {
          return apiError(404, "not found");
        }
        const where = state.branchList.find((b) => b.id === subId);
        if (!where || state.noStaffEdit.has(subId ?? "")) {
          return apiError(403, "forbidden");
        }
        if (id === user.id) {
          return problems("role_id", "you cannot change your own role");
        }
        const has = found.branches.find((a) => a.branch.id === subId);
        if (call.method === "PUT") {
          const roleId = (call.body as { role_id?: string } | undefined)
            ?.role_id;
          const chosen = state.roles.find((r) => r.id === roleId);
          if (!chosen) {
            return problems("role_id", "does not exist");
          }
          if (state.holdsMore.has(found.id) && has) {
            return problems("role_id", "holds a permission you do not hold");
          }
          if (chosen.permissions.some((p) => !state.held.includes(p))) {
            return problems("role_id", "grants a permission you do not hold");
          }
          if (state.lockout.has(found.id)) {
            return problems(
              "role_id",
              "would leave nobody able to manage roles and staff",
            );
          }
          const next: StaffAssignment = {
            branch: where,
            role: { id: chosen.id, name: chosen.name },
            version: (has?.version ?? 0) + 1,
            editable: true,
            reason: null,
          };
          found.branches = [
            ...found.branches.filter((a) => a.branch.id !== subId),
            next,
          ].sort((a, b) => a.branch.code.localeCompare(b.branch.code));
          return json(200, {
            data: {
              staff_id: found.id,
              branch_id: where.id,
              role: next.role,
              version: next.version,
            },
          });
        }
        if (call.method === "DELETE") {
          if (!has) {
            return apiError(404, "not found");
          }
          if (state.holdsMore.has(found.id)) {
            return problems("role_id", "holds a permission you do not hold");
          }
          if (state.lockout.has(found.id)) {
            return problems(
              "role_id",
              "would leave nobody able to manage roles and staff",
            );
          }
          found.branches = found.branches.filter((a) => a.branch.id !== subId);
          return json(200, {
            data: { staff_id: found.id, branch_id: where.id },
          });
        }
        return apiError(405, "method not allowed");
      }
      if (id === undefined && call.method === "GET") {
        const ids = url.searchParams.get("ids");
        if (ids !== null) {
          const wanted = ids.split(",");
          return json(200, {
            data: state.staff
              .filter((row) => wanted.includes(row.id))
              .map(present),
          });
        }
        let rows = [...state.staff];
        type Filter = {
          field?: string;
          operator: string;
          value: unknown;
        };
        const filters = JSON.parse(
          url.searchParams.get("filters") ?? "[]",
        ) as Filter[];
        for (const filter of filters) {
          if (filter.operator === "or" && Array.isArray(filter.value)) {
            const words = (filter.value as Filter[]).map((f) =>
              String(f.value).toLowerCase(),
            );
            rows = rows.filter((row) =>
              words.some(
                (w) =>
                  row.name.toLowerCase().includes(w) ||
                  row.email.toLowerCase().includes(w),
              ),
            );
          } else if (filter.field === "is_active" && filter.operator === "eq") {
            rows = rows.filter((row) => row.is_active === filter.value);
          } else {
            return apiError(422, "Validation failed", {
              filters: ["unknown field"],
            });
          }
        }
        const sorts = (url.searchParams.get("sort") ?? "name").split(",");
        const sortable = [
          "name",
          "email",
          "is_active",
          "created_at",
          "updated_at",
        ];
        if (sorts.some((sort) => !sortable.includes(sort.replace(/^-/, "")))) {
          return apiError(422, "Validation failed", {
            sort: ["unknown field"],
          });
        }
        rows.sort((a, b) => {
          for (const sort of sorts) {
            const desc = sort.startsWith("-");
            const key = (desc ? sort.slice(1) : sort) as "name" | "email";
            const result = String(a[key]).localeCompare(String(b[key]));
            if (result !== 0) {
              return desc ? -result : result;
            }
          }
          return a.id.localeCompare(b.id);
        });
        const perPage = Number(url.searchParams.get("per_page") ?? 20);
        const page = Number(url.searchParams.get("page") ?? 1);
        return json(200, {
          data: rows.slice((page - 1) * perPage, page * perPage).map(present),
          total: rows.length,
        });
      }
      if (id !== undefined && call.method === "GET") {
        return found
          ? json(200, { data: present(found) })
          : apiError(404, "not found");
      }
      if (id !== undefined && call.method === "PATCH") {
        const body = (call.body ?? {}) as Record<string, unknown>;
        const errors: Record<string, string[]> = {};
        if (body["version"] === undefined || body["version"] === null) {
          errors["version"] = ["is required"];
        }
        if ("name" in body) {
          const name =
            typeof body["name"] === "string" ? body["name"].trim() : "";
          if (name === "") {
            errors["name"] = ["is required"];
          } else if ([...name].length > 100) {
            errors["name"] = ["must be at most 100 characters"];
          }
        }
        if (Object.keys(errors).length > 0) {
          return apiError(422, "Validation failed", errors);
        }
        if (body["is_active"] === false && id === user.id) {
          return problems("is_active", "you cannot deactivate yourself");
        }
        if (!found) {
          return apiError(404, "not found");
        }
        if (found.version !== body["version"]) {
          return apiError(409, "record was changed by someone else");
        }
        if (
          typeof body["is_active"] === "boolean" &&
          body["is_active"] !== found.is_active
        ) {
          if (state.holdsMore.has(found.id)) {
            return problems("is_active", "holds a permission you do not hold");
          }
          if (body["is_active"] === false && state.lockout.has(found.id)) {
            return problems(
              "is_active",
              "would leave nobody able to manage roles and staff",
            );
          }
          found.is_active = body["is_active"];
        }
        if (typeof body["name"] === "string") {
          found.name = body["name"].trim();
        }
        found.version += 1;
        found.updated_at = now;
        return json(200, { data: present(found) });
      }
      return apiError(405, "method not allowed");
    }

    // invitations
    const found = state.invitations.find((row) => row.id === id);
    if (id === undefined && call.method === "GET") {
      const ids = url.searchParams.get("ids");
      if (ids !== null) {
        const wanted = ids.split(",");
        return json(200, {
          data: state.invitations.filter((row) => wanted.includes(row.id)),
        });
      }
      const wanted = (
        JSON.parse(url.searchParams.get("filters") ?? "[]") as {
          field?: string;
          operator: string;
          value: unknown;
        }[]
      ).find((f) => f.field === "status" && f.operator === "eq")?.value;
      const rows = state.invitations
        .filter((row) => wanted === undefined || row.status === wanted)
        .sort((a, b) => b.created_at.localeCompare(a.created_at));
      const perPage = Number(url.searchParams.get("per_page") ?? 20);
      const page = Number(url.searchParams.get("page") ?? 1);
      return json(200, {
        data: rows.slice((page - 1) * perPage, page * perPage),
        total: rows.length,
      });
    }
    const throttled = () =>
      state.sent >= state.invitationLimit
        ? apiError(429, "too many attempts", undefined, {
            "Retry-After": "1800",
          })
        : undefined;
    if (id === undefined && call.method === "POST") {
      const body = (call.body ?? {}) as Record<string, string>;
      const errors: Record<string, string[]> = {};
      if (!body["email"]?.includes("@")) {
        errors["email"] = ["must be a valid email address"];
      }
      if (!body["name"]?.trim()) {
        errors["name"] = ["is required"];
      }
      if (Object.keys(errors).length > 0) {
        return apiError(422, "Validation failed", errors);
      }
      const limited = throttled();
      if (limited) {
        return limited;
      }
      const where = state.branchList.find((b) => b.id === body["branch_id"]);
      if (!where || state.noStaffEdit.has(where.id)) {
        return apiError(403, "forbidden");
      }
      const chosen = state.roles.find((r) => r.id === body["role_id"]);
      if (!chosen) {
        return problems("role_id", "does not exist");
      }
      if (chosen.permissions.some((p) => !state.held.includes(p))) {
        return problems("role_id", "grants a permission you do not hold");
      }
      const email = (body["email"] ?? "").trim().toLowerCase();
      if (state.staff.some((s) => s.email === email)) {
        return problems("email", "already exists");
      }
      if (
        state.invitations.some(
          (i) =>
            i.email === email &&
            (i.status === "pending" || i.status === "expired"),
        )
      ) {
        return problems("email", "already invited");
      }
      state.sent += 1;
      const row: Invitation = {
        id: `0194a8f0-0000-7000-8000-0000000000f${state.invitations.length.toString(16)}`,
        email,
        name: (body["name"] ?? "").trim(),
        branch: { id: where.id, code: where.code, name: where.name },
        role: { id: chosen.id, name: chosen.name },
        status: "pending",
        invited_by: { id: user.id, name: user.name },
        expires_at: "2026-12-30T09:00:00Z",
        accepted_at: null,
        revoked_at: null,
        version: 1,
        created_at: now,
      };
      state.invitations.push(row);
      return json(201, { data: row });
    }
    if (id !== undefined && (call.method === "DELETE" || sub === "resend")) {
      if (!found) {
        return apiError(404, "not found");
      }
      if (found.status === "accepted" || found.status === "revoked") {
        return apiError(409, "invitation is no longer open");
      }
      if (found.id === invitation.big) {
        return problems("id", "holds a permission you do not hold");
      }
      if (sub === "resend") {
        const limited = throttled();
        if (limited) {
          return limited;
        }
        state.sent += 1;
        found.status = "pending";
        found.version += 1;
        found.expires_at = "2026-12-31T09:00:00Z";
      } else {
        found.status = "revoked";
        found.revoked_at = now;
        found.version += 1;
      }
      return json(200, { data: found });
    }
    return apiError(405, "method not allowed");
  };

  const fetchMock = vi.fn(async (input: string, init: RequestInit = {}) => {
    const method = init.method ?? "GET";
    const call: Call = {
      method,
      path: input,
      headers: new Headers(init.headers),
      body:
        typeof init.body === "string"
          ? JSON.parse(init.body)
          : init.body instanceof FormData
            ? init.body
            : undefined,
    };
    calls.push(call);
    const key = `${method} ${input}`;
    // A request held by `hold` waits here, after it was recorded, until it is
    // released.
    await (holds.get(key) ?? holds.get(`${method} ${input.split("?")[0]}`));
    for (const held of [...heldWhen]) {
      if (
        (held.key === key || held.key === `${method} ${input.split("?")[0]}`) &&
        held.when(call)
      ) {
        await held.promise;
      }
    }
    // An override may name the path with or without the query string.
    const handler =
      overrides.get(key) ??
      overrides.get(`${method} ${input.split("?")[0]}`) ??
      routes[key];
    if (handler) {
      return handler(call);
    }
    return (
      suppliersApi(call) ??
      rolesApi(call) ??
      staffApi(call) ??
      stockApi(call) ??
      ledgerApi(call) ??
      categoriesApi(call) ??
      uploadsApi(call) ??
      productsApi(call) ??
      apiError(404, "not found")
    );
  });
  vi.stubGlobal("fetch", fetchMock);

  return {
    state,
    calls,
    fetchMock,
    // Replace the answer to one route, e.g. "PATCH /api/v1/auth/me".
    on(key: string, handler: Handler) {
      overrides.set(key, handler);
    },
    // Puts the fake's own answer back.
    off(key: string) {
      overrides.delete(key);
    },
    // Keeps the answer to one route back, so a test can look at the screen
    // while the request is on its way. Returns the function that lets it go.
    // With `when`, only the calls it accepts are kept back (those of one
    // branch, say) and others of the route are answered at once.
    hold(key: string, when?: (call: Call) => boolean) {
      let release!: () => void;
      const promise = new Promise<void>((resolve) => (release = resolve));
      if (when) {
        const held = { key, when, promise };
        heldWhen.push(held);
        return () => {
          heldWhen.splice(heldWhen.indexOf(held), 1);
          release();
        };
      }
      holds.set(key, promise);
      return () => {
        holds.delete(key);
        release();
      };
    },
    called(key: string) {
      return calls.filter((call) => `${call.method} ${call.path}` === key);
    },
  };
}
