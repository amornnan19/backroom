-- The product with its category's name, for every response that shows one.
-- name: GetProduct :one
select p.id, p.sku, p.name, p.status, p.price, p.cost_price, p.category_id,
       c.name as category_name, p.image_upload_id, p.version, p.created_at, p.updated_at
from products p
join categories c on c.id = p.category_id
where p.id = $1;

-- name: ListProductVariants :many
select * from product_variants
where product_id = $1
order by sku, id;

-- name: InsertProduct :one
insert into products (id, sku, name, category_id, status, price, cost_price, image_upload_id)
values ($1, $2, $3, $4, $5, $6, $7, $8)
returning id;

-- name: InsertProductVariant :exec
insert into product_variants (id, product_id, sku, name, price_delta)
values ($1, $2, $3, $4, $5);

-- The versioned update. A field is left alone when its value is null, except
-- the image, which is left alone unless set_image_upload_id is true (and then
-- a null removes it). It always bumps the version, so a change that touches only variants moves it
-- too. No row comes back when the id is unknown or the version is stale; the
-- handler then asks ProductExists to tell the two apart.
-- name: UpdateProduct :one
update products set
  sku = coalesce(sqlc.narg(sku), sku),
  name = coalesce(sqlc.narg(name), name),
  category_id = coalesce(sqlc.narg(category_id), category_id),
  status = coalesce(sqlc.narg(status), status),
  price = coalesce(sqlc.narg(price), price),
  cost_price = coalesce(sqlc.narg(cost_price), cost_price),
  image_upload_id = case when sqlc.arg(set_image_upload_id)::boolean then sqlc.narg(image_upload_id) else image_upload_id end,
  version = version + 1,
  updated_at = now()
where id = sqlc.arg(id) and version = sqlc.arg(version)
returning id, price;

-- name: ProductExists :one
select exists (select 1 from products where id = $1);

-- Locks every variant of the product in ascending id order (the project's
-- lock order) and returns their ids.
-- name: LockProductVariants :many
select id from product_variants
where product_id = $1
order by id
for no key update;

-- Moves every listed variant whose SKU is about to change to a placeholder, so
-- the final values can be written in any order (a swap or a chain of renames).
-- The `~` is a character the API's SKU pattern refuses, so no valid SKU equals
-- a placeholder; the id makes each one unique.
-- name: ParkProductVariantSkus :exec
update product_variants set sku = '~' || id::text
where product_id = sqlc.arg(product_id)
  and id = any(sqlc.arg(ids)::uuid[])
  and sku <> (sqlc.arg(skus)::text[])[array_position(sqlc.arg(ids)::uuid[], id)];

-- name: UpdateProductVariant :execrows
update product_variants set
  sku = sqlc.arg(sku),
  name = sqlc.arg(name),
  price_delta = sqlc.arg(price_delta),
  version = version + 1,
  updated_at = now()
where id = sqlc.arg(id) and product_id = sqlc.arg(product_id)
  and (sku, name, price_delta) is distinct from (sqlc.arg(sku)::text, sqlc.arg(name)::text, sqlc.arg(price_delta)::bigint);

-- name: DeleteProductVariants :exec
delete from product_variants
where product_id = sqlc.arg(product_id) and id = any(sqlc.arg(ids)::uuid[]);

-- True when some variant of the product would sell for less than 0 at price.
-- name: ProductHasNegativeVariantPrice :one
select exists (
  select 1 from product_variants
  where product_id = sqlc.arg(product_id) and sqlc.arg(price)::bigint + price_delta < 0
);

-- The variants that already hold one of these SKUs, to tell which submitted
-- SKU a unique violation was about.
-- name: VariantsBySku :many
select id, sku from product_variants where sku = any(sqlc.arg(skus)::text[]);

-- Locks the product row and returns its status, for a delete.
-- name: LockProductStatus :one
select status from products where id = $1 for update;

-- name: DeleteProduct :exec
delete from products where id = $1;
