-- +goose Up
create table branches (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    name       text not null,
    code       text not null unique check (code ~ '^[A-Z0-9]{2,8}$'),
    is_active  boolean not null default true
);

create table staff (
    id            uuid primary key default uuidv7(),
    created_at    timestamptz not null default now(),
    updated_at    timestamptz not null default now(),
    version       integer not null default 1 check (version >= 1),
    email         text not null,
    name          text not null,
    password_hash text not null,
    is_active     boolean not null default true,
    locale        text not null default 'th' check (locale in ('th', 'en'))
);
create unique index staff_email_lower_key on staff (lower(email));

create table roles (
    id          uuid primary key default uuidv7(),
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    version     integer not null default 1 check (version >= 1),
    name        text not null unique,
    permissions text[] not null default '{}'
);

create table staff_branches (
    id         uuid primary key default uuidv7(),
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now(),
    version    integer not null default 1 check (version >= 1),
    staff_id   uuid not null references staff (id) on delete cascade,
    branch_id  uuid not null references branches (id) on delete restrict,
    role_id    uuid not null references roles (id) on delete restrict,
    unique (staff_id, branch_id)
);
create index staff_branches_branch_id_idx on staff_branches (branch_id);
create index staff_branches_role_id_idx on staff_branches (role_id);

-- The row the API locks to allocate order and purchase order numbers.
create table document_counters (
    branch_id  uuid not null references branches (id) on delete restrict,
    kind       text not null check (kind in ('order', 'purchase_order')),
    period     char(4) not null check (period ~ '^[0-9]{2}(0[1-9]|1[0-2])$'),
    last_value integer not null default 0 check (last_value >= 0),
    primary key (branch_id, kind, period)
);

-- +goose Down
drop table document_counters;
drop table staff_branches;
drop table roles;
drop table staff;
drop table branches;
