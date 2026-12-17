-- name: GetBranch :one
select * from branches where id = $1;

-- name: ListActiveBranches :many
select * from branches where is_active order by code;
