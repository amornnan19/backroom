-- +goose Up
create table uploads (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    path       text not null unique,
    mime       text not null,
    size       bigint not null check (size > 0),
    staff_id   uuid not null references staff (id) on delete restrict
);
create index uploads_staff_id_idx on uploads (staff_id);

create table categories (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    name       text not null,
    parent_id  uuid references categories (id) on delete restrict,
    position   integer not null default 0,
    check (parent_id is null or parent_id <> id)
);
create index categories_parent_id_idx on categories (parent_id);

create table products (
    id              uuid primary key default uuidv7(),
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now(),
    version         integer not null default 1 check (version >= 1),
    sku             text not null unique,
    name            text not null,
    category_id     uuid not null references categories (id) on delete restrict,
    status          text not null default 'draft' check (status in ('draft', 'active', 'archived')),
    price           bigint not null check (price >= 0),
    cost_price      bigint not null default 0 check (cost_price >= 0),
    image_upload_id uuid references uploads (id) on delete restrict
);
create index products_category_id_idx on products (category_id);
create index products_image_upload_id_idx on products (image_upload_id);

create table product_variants (
    id          uuid primary key default uuidv7(),
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    version     integer not null default 1 check (version >= 1),
    product_id  uuid not null references products (id) on delete cascade,
    sku         text not null unique,
    name        text not null,
    price_delta bigint not null default 0
);
create index product_variants_product_id_idx on product_variants (product_id);

create table suppliers (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    name       text not null,
    phone      text,
    email      text
);

-- +goose Down
drop table suppliers;
drop table product_variants;
drop table products;
drop table categories;
drop table uploads;
