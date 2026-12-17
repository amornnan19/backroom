-- +goose Up
create table stock_levels (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    branch_id  uuid not null references branches (id) on delete restrict,
    variant_id uuid not null references product_variants (id) on delete restrict,
    on_hand    integer not null default 0 check (on_hand >= 0),
    reserved   integer not null default 0 check (reserved >= 0),
    check (reserved <= on_hand),
    unique (branch_id, variant_id)
);
create index stock_levels_variant_id_idx on stock_levels (variant_id);

-- +goose Down
drop table stock_levels;
