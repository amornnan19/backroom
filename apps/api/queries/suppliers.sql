-- name: GetSupplier :one
select * from suppliers where id = $1;

-- name: InsertSupplier :one
insert into suppliers (id, name, phone, email)
values ($1, $2, $3, $4)
returning *;

-- The versioned update. A field is left alone when its value is null (name) or
-- its set_* flag is false (phone, email), so a null can also clear a field.
-- No row comes back when the id is unknown or the version is stale; the
-- handler then asks SupplierExists to tell the two apart.
-- name: UpdateSupplier :one
update suppliers set
  name = coalesce(sqlc.narg(name), name),
  phone = case when sqlc.arg(set_phone)::boolean then sqlc.narg(phone) else phone end,
  email = case when sqlc.arg(set_email)::boolean then sqlc.narg(email) else email end,
  version = version + 1,
  updated_at = now()
where id = sqlc.arg(id) and version = sqlc.arg(version)
returning *;

-- name: SupplierExists :one
select exists (select 1 from suppliers where id = $1);

-- name: DeleteSupplier :one
delete from suppliers where id = $1
returning *;
