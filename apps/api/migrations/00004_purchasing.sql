-- +goose Up
create table purchase_orders (
    id          uuid primary key default uuidv7(),
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    version     integer not null default 1 check (version >= 1),
    po_number   text not null unique,
    branch_id   uuid not null references branches (id) on delete restrict,
    supplier_id uuid not null references suppliers (id) on delete restrict,
    status      text not null default 'draft' check (status in ('draft', 'ordered', 'received', 'cancelled')),
    total       bigint not null default 0 check (total >= 0)
);
create index purchase_orders_branch_id_idx on purchase_orders (branch_id);
create index purchase_orders_supplier_id_idx on purchase_orders (supplier_id);

create table purchase_order_lines (
    id                uuid primary key default uuidv7(),
    created_at        timestamptz not null default now(),
    updated_at        timestamptz not null default now(),
    version           integer not null default 1 check (version >= 1),
    purchase_order_id uuid not null references purchase_orders (id) on delete cascade,
    variant_id        uuid not null references product_variants (id) on delete restrict,
    qty               integer not null check (qty > 0),
    unit_cost         bigint not null check (unit_cost >= 0),
    unique (purchase_order_id, variant_id)
);
create index purchase_order_lines_variant_id_idx on purchase_order_lines (variant_id);

-- +goose Down
drop table purchase_order_lines;
drop table purchase_orders;
