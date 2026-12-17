-- +goose Up
-- Server-side sessions. Only the SHA-256 of the cookie token is stored, so a
-- database leak does not yield usable sessions.
create table sessions (
    id           uuid primary key default uuidv7(),
    staff_id     uuid not null references staff (id) on delete cascade,
    token_hash   bytea not null unique,
    csrf_token   text not null,
    created_at   timestamptz not null default now(),
    last_seen_at timestamptz not null default now(),
    expires_at   timestamptz not null,
    ip           inet,
    user_agent   text
);
create index sessions_staff_id_idx on sessions (staff_id);
create index sessions_expires_at_idx on sessions (expires_at);

-- Password reset tokens, stored as a hash like sessions. used_at is set once.
create table password_resets (
    id         uuid primary key default uuidv7(),
    staff_id   uuid not null references staff (id) on delete cascade,
    token_hash bytea not null unique,
    created_at timestamptz not null default now(),
    expires_at timestamptz not null,
    used_at    timestamptz
);
create index password_resets_staff_id_idx on password_resets (staff_id);

-- Login attempt counters. The key is a text label ('acct:<email>', 'ip:<addr>',
-- 'forgot:<addr>'), not an id, by design.
create table login_throttle (
    key               text primary key,
    failures          integer not null check (failures >= 0),
    window_started_at timestamptz not null,
    locked_until      timestamptz
);
-- Serves the best-effort cleanup of rows whose window is long over.
create index login_throttle_window_started_at_idx on login_throttle (window_started_at);

-- +goose Down
drop table login_throttle;
drop table password_resets;
drop table sessions;
