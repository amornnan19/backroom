-- +goose Up
create table customers (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    name       text not null,
    phone      text,
    email      text
);

create table orders (
    id           uuid primary key default uuidv7(),
    created_at   timestamptz not null default now(),
    updated_at   timestamptz not null default now(),
    version      integer not null default 1 check (version >= 1),
    order_number text not null unique,
    branch_id    uuid not null references branches (id) on delete restrict,
    customer_id  uuid references customers (id) on delete restrict,
    status       text not null default 'pending' check (status in ('pending', 'paid', 'packed', 'shipped', 'completed', 'cancelled', 'refunded')),
    total        bigint not null default 0 check (total >= 0)
);
create index orders_branch_id_idx on orders (branch_id);
create index orders_customer_id_idx on orders (customer_id);

create table order_lines (
    id            uuid primary key default uuidv7(),
    created_at    timestamptz not null default now(),
    updated_at    timestamptz not null default now(),
    version       integer not null default 1 check (version >= 1),
    order_id      uuid not null references orders (id) on delete cascade,
    variant_id    uuid not null references product_variants (id) on delete restrict,
    qty           integer not null check (qty > 0),
    unit_price    bigint not null check (unit_price >= 0),
    name_snapshot text not null,
    unique (order_id, variant_id)
);
create index order_lines_variant_id_idx on order_lines (variant_id);

-- Append-only ledger: no updated_at, no version. It lives here, not with
-- stock_levels, because it references orders and purchase_orders.
create table stock_movements (
    id                uuid primary key default uuidv7(),
    created_at        timestamptz not null default now(),
    branch_id         uuid not null references branches (id) on delete restrict,
    variant_id        uuid not null references product_variants (id) on delete restrict,
    delta             integer not null check (delta <> 0),
    reason            text not null check (reason in ('purchase', 'sale', 'return', 'adjustment', 'transfer')),
    order_id          uuid references orders (id) on delete restrict,
    purchase_order_id uuid references purchase_orders (id) on delete restrict,
    staff_id          uuid references staff (id) on delete restrict,
    note              text,
    check (num_nonnulls(order_id, purchase_order_id) <= 1),
    check ((reason = 'purchase') = (purchase_order_id is not null)),
    check ((reason in ('sale', 'return')) = (order_id is not null)),
    check ((reason = 'purchase' and delta > 0)
        or (reason = 'sale' and delta < 0)
        or (reason = 'return' and delta > 0)
        or reason in ('adjustment', 'transfer'))
);
create index stock_movements_ledger_idx on stock_movements (branch_id, variant_id, id);
create index stock_movements_variant_id_idx on stock_movements (variant_id);
create index stock_movements_order_id_idx on stock_movements (order_id);
create index stock_movements_purchase_order_id_idx on stock_movements (purchase_order_id);
create index stock_movements_staff_id_idx on stock_movements (staff_id);

-- Each document moves a variant's stock at most once per reason.
create unique index stock_movements_purchase_once on stock_movements (purchase_order_id, variant_id) where reason = 'purchase';
create unique index stock_movements_sale_once on stock_movements (order_id, variant_id) where reason = 'sale';
create unique index stock_movements_return_once on stock_movements (order_id, variant_id) where reason = 'return';

-- +goose StatementBegin
create function stock_movements_append_only() returns trigger
language plpgsql as $$
begin
    raise exception 'stock_movements is append-only: % is not allowed', tg_op
        using errcode = 'restrict_violation';
end;
$$;
-- +goose StatementEnd

create trigger stock_movements_append_only
    before update or delete on stock_movements
    for each row execute function stock_movements_append_only();

-- +goose Down
drop table stock_movements;
drop function stock_movements_append_only();
drop table order_lines;
drop table orders;
drop table customers;
