-- Taken first by every transaction that changes a role or an assignment, so
-- the "somebody can still manage roles and staff" check below sees the writes
-- of every earlier one. It is taken before any row lock.
-- name: LockRoleChanges :exec
select pg_advisory_xact_lock(sqlc.arg(key)::bigint);

-- name: GetRole :one
select r.id, r.created_at, r.updated_at, r.version, r.name, r.permissions,
       (select count(distinct sb.staff_id) from staff_branches sb where sb.role_id = r.id)::integer as staff_count
from roles r where r.id = $1;

-- name: InsertRole :one
insert into roles (id, name, permissions) values ($1, $2, $3)
returning *;

-- The versioned update. A field is left alone when its value is null. No row
-- comes back when the id is unknown or the version is stale; the handler then
-- asks RoleExists. old_permissions is what the role held before this write.
-- name: UpdateRole :one
update roles r set
  name = coalesce(sqlc.narg(name), r.name),
  permissions = coalesce(sqlc.narg(permissions)::text[], r.permissions),
  version = r.version + 1,
  updated_at = now()
from (select o.permissions from roles o where o.id = sqlc.arg(id)) old
where r.id = sqlc.arg(id) and r.version = sqlc.arg(version)
returning r.id, r.created_at, r.updated_at, r.version, r.name, r.permissions, old.permissions as old_permissions;

-- name: RoleExists :one
select exists (select 1 from roles where id = $1);

-- `on delete restrict` from staff_branches: a role in use fails with 23001.
-- name: DeleteRole :one
delete from roles where id = $1
returning *;

-- The staff members who can still manage roles and staff: active, with active
-- branches, and between their assignments holding both roles:edit and
-- staff:edit.
-- name: CountRoleManagers :one
select count(*)::integer from (
  select sb.staff_id
  from staff_branches sb
  join staff s on s.id = sb.staff_id and s.is_active
  join branches b on b.id = sb.branch_id and b.is_active
  join roles r on r.id = sb.role_id
  cross join lateral unnest(r.permissions) as p
  where p in ('roles:edit', 'staff:edit')
  group by sb.staff_id
  having count(distinct p) = 2
) managers;

-- name: StaffExists :one
select exists (select 1 from staff where id = $1);

-- name: UpsertStaffBranch :one
insert into staff_branches (id, staff_id, branch_id, role_id) values ($1, $2, $3, $4)
on conflict (staff_id, branch_id) do update
  set role_id = excluded.role_id, updated_at = now(), version = staff_branches.version + 1
returning *;

-- name: DeleteStaffBranch :execrows
delete from staff_branches where staff_id = $1 and branch_id = $2;

-- What the role of a staff member in a branch grants. No row: no assignment.
-- name: GetAssignmentPermissions :one
select r.permissions
from staff_branches sb
join roles r on r.id = sb.role_id
where sb.staff_id = $1 and sb.branch_id = $2;
