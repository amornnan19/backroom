-- +goose Up
-- Append-only ledger: no updated_at, no version.
create table audit_logs (
    id            uuid primary key default uuidv7(),
    created_at    timestamptz not null default now(),
    staff_id      uuid references staff (id) on delete restrict,
    branch_id     uuid references branches (id) on delete restrict,
    resource      text not null,
    action        text not null,
    record_id     uuid,
    data          jsonb,
    previous_data jsonb,
    name          text
);
create index audit_logs_resource_idx on audit_logs (resource, record_id, id);
create index audit_logs_staff_id_idx on audit_logs (staff_id);
create index audit_logs_branch_id_idx on audit_logs (branch_id);

-- Only `name` may change: it is a label set through PATCH /audit-logs/{id}.
-- Comparing whole rows as jsonb protects a column added later automatically.
-- +goose StatementBegin
create function audit_logs_append_only() returns trigger
language plpgsql as $$
begin
    if tg_op = 'DELETE' then
        raise exception 'audit_logs is append-only: DELETE is not allowed'
            using errcode = 'restrict_violation';
    end if;
    if (to_jsonb(new) - 'name') is distinct from (to_jsonb(old) - 'name') then
        raise exception 'audit_logs is append-only: only name may be updated'
            using errcode = 'restrict_violation';
    end if;
    return new;
end;
$$;
-- +goose StatementEnd

create trigger audit_logs_append_only
    before update or delete on audit_logs
    for each row execute function audit_logs_append_only();

-- +goose Down
drop table audit_logs;
drop function audit_logs_append_only();
