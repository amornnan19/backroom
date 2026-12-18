-- name: InsertUpload :one
insert into uploads (id, path, mime, size, staff_id)
values ($1, $2, $3, $4, $5)
returning *;

-- name: GetUpload :one
select * from uploads where id = $1;
