-- name: GetBranch :one
select * from branches where id = $1;

-- name: ListActiveBranches :many
select * from branches where is_active order by code;

-- The branch check of a tenant route, run on every request: the role of the
-- staff member in the branch with its permissions, and no row when the branch
-- does not exist, is inactive or is not assigned to them.
-- name: GetBranchAccess :one
select sb.role_id, r.permissions
from staff_branches sb
join branches b on b.id = sb.branch_id
join roles r on r.id = sb.role_id
where sb.staff_id = $1 and sb.branch_id = $2 and b.is_active;

-- The permissions of a staff member over global data: the union over every
-- assignment to an active branch. Run on every request.
-- name: GlobalPermissions :many
select distinct p::text as permission
from staff_branches sb
join branches b on b.id = sb.branch_id and b.is_active
join roles r on r.id = sb.role_id
cross join lateral unnest(r.permissions) as p
where sb.staff_id = $1
order by 1;

-- Every branch, for the forms that pick one.
-- name: ListAllBranches :many
select id, code, name, is_active from branches order by code;
