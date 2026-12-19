-- name: GetBranch :one
select * from branches where id = $1;

-- name: ListActiveBranches :many
select * from branches where is_active order by code;

-- The branch check of a tenant route, run on every request: the role of the
-- staff member in the branch, and no row when the branch does not exist, is
-- inactive or is not assigned to them.
-- name: GetBranchRole :one
select sb.role_id
from staff_branches sb
join branches b on b.id = sb.branch_id
where sb.staff_id = $1 and sb.branch_id = $2 and b.is_active;
