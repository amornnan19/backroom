-- name: GetStaffView :one
select id, name, email, is_active, locale, version, created_at, updated_at
from staff where id = $1;

-- Every assignment of the given staff members, in one statement, so a list
-- page does not query per row.
-- name: ListStaffAssignments :many
select sb.staff_id, sb.version, b.id as branch_id, b.code as branch_code, b.name as branch_name,
       b.is_active as branch_is_active, r.id as role_id, r.name as role_name, r.permissions as role_permissions
from staff_branches sb
join branches b on b.id = sb.branch_id
join roles r on r.id = sb.role_id
where sb.staff_id = any(@staff_ids::uuid[])
order by sb.staff_id, b.code;

-- What the caller holds in each active branch they are assigned to, to say
-- which assignments of a member they may change.
-- name: ListCallerBranchPermissions :many
select sb.branch_id, r.permissions
from staff_branches sb
join branches b on b.id = sb.branch_id and b.is_active
join roles r on r.id = sb.role_id
where sb.staff_id = $1;

-- The versioned update. A field is left alone when its value is null. No row
-- comes back when the id is unknown or the version is stale; the handler then
-- asks StaffExists. old_is_active is what the member was before this write.
-- name: UpdateStaff :one
update staff s set
  name = coalesce(sqlc.narg(name), s.name),
  is_active = coalesce(sqlc.narg(is_active)::boolean, s.is_active),
  version = s.version + 1,
  updated_at = now()
from (select o.is_active from staff o where o.id = sqlc.arg(id)) old
where s.id = sqlc.arg(id) and s.version = sqlc.arg(version)
returning s.id, s.name, s.email, s.is_active, s.locale, s.version, s.created_at, s.updated_at, old.is_active as old_is_active;

-- A deactivated member's open reset links stop working.
-- name: MarkStaffResetsUsed :exec
update password_resets set used_at = $2 where staff_id = $1 and used_at is null;

-- name: StaffEmailExists :one
select exists (select 1 from staff where lower(email) = $1);

-- name: InsertStaff :exec
insert into staff (id, email, name, password_hash) values ($1, $2, $3, $4);
