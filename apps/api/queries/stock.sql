-- A tenant-scoped record is looked up by id and branch together: a level of
-- another branch is no row, so the handler answers 404.
-- name: GetStockLevel :one
select sl.id, v.id as variant_id, v.sku as variant_sku, v.name as variant_name,
       p.id as product_id, p.sku as product_sku, p.name as product_name,
       sl.on_hand, sl.reserved, sl.version, sl.created_at, sl.updated_at
from stock_levels sl
join product_variants v on v.id = sl.variant_id
join products p on p.id = v.product_id
where sl.id = $1 and sl.branch_id = $2;

-- A movement is looked up by id and branch together, like a level.
-- name: GetStockMovement :one
select m.id, m.created_at, v.id as variant_id, v.sku as variant_sku, v.name as variant_name,
       p.id as product_id, p.sku as product_sku, p.name as product_name,
       m.delta, m.reason, m.order_id, m.purchase_order_id,
       s.id as staff_id, s.name as staff_name, m.note
from stock_movements m
join product_variants v on v.id = m.variant_id
join products p on p.id = v.product_id
left join staff s on s.id = m.staff_id
where m.id = $1 and m.branch_id = $2;
