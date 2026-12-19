-- +goose Up
-- An invitation to join the team. The person is not a staff row until they
-- accept, so an open invitation never counts as a manager and cannot sign in.
-- Only the SHA-256 of the token in the emailed link is stored, like sessions
-- and password resets. Its status is derived: accepted, revoked, expired
-- (expires_at has passed) or pending.
create table invitations (
    id                uuid primary key default uuidv7(),
    created_at        timestamptz not null default now(),
    updated_at        timestamptz not null default now(),
    version           integer not null default 1 check (version >= 1),
    email             text not null check (email = lower(email)),
    name              text not null,
    branch_id         uuid not null references branches (id) on delete restrict,
    role_id           uuid references roles (id) on delete set null,
    invited_by        uuid not null references staff (id) on delete restrict,
    token_hash        bytea not null unique,
    expires_at        timestamptz not null,
    accepted_at       timestamptz,
    revoked_at        timestamptz,
    accepted_staff_id uuid references staff (id) on delete restrict,
    check (not (accepted_at is not null and revoked_at is not null)),
    check ((accepted_at is null) = (accepted_staff_id is null)),
    -- A closed invitation is history and does not pin its role: deleting the
    -- role clears role_id. An open one (pending or expired, which can still be
    -- resent) needs its role, so deleting that role is refused.
    constraint invitations_open_has_role check (role_id is not null or accepted_at is not null or revoked_at is not null)
);
-- One open invitation per address.
create unique index invitations_open_email_key on invitations (email)
    where accepted_at is null and revoked_at is null;
create index invitations_created_at_idx on invitations (created_at);

-- +goose Down
drop table invitations;
