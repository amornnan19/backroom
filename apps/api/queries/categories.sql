-- name: GetCategory :one
select * from categories where id = $1;

-- `for no key update`, not `for update`: a move never changes the key, and
-- the stronger lock would block the foreign-key check of a product insert.
-- name: GetCategoryForUpdate :one
select * from categories where id = $1 for no key update;

-- Takes the lock every structural change of the category tree (create, move,
-- delete) holds until its transaction ends, so two of them never interleave.
-- It is taken before any row lock on categories.
-- name: LockCategoryTree :exec
select pg_advisory_xact_lock(sqlc.arg(key)::bigint);

-- The whole tree, flat, siblings in display order. `product_count` is the
-- number of products directly in the category. One row more than the handler
-- allows is fetched, so the handler can tell the tree is too big.
-- name: CategoryTreeRows :many
select c.id, c.name, c.parent_id, c.position, c.version,
       (select count(*) from products p where p.category_id = c.id)::integer as product_count
from categories c
order by c.position, c.name, c.id
limit 5001;

-- The category and its ancestors, the category first: depth 1 is the category
-- itself, so the root of its branch has the largest depth, which is the
-- category's own depth in the tree. No rows when it does not exist. The
-- depth limit stops a tree damaged by hand from looping.
-- name: CategoryChain :many
with recursive up as (
    select c0.id, c0.parent_id, 1 as depth from categories c0 where c0.id = $1
    union all
    select c.id, c.parent_id, up.depth + 1
    from categories c join up on c.id = up.parent_id
    where up.depth < 20
)
select id, depth::integer as depth from up order by depth;

-- The height of the subtree under (and including) a category: 1 for a leaf.
-- name: CategorySubtreeHeight :one
with recursive down as (
    select c0.id, 1 as height from categories c0 where c0.id = $1
    union all
    select c.id, down.height + 1
    from categories c join down on c.parent_id = down.id
    where down.height < 20
)
select coalesce(max(height), 0)::integer from down;

-- The ids of the children of a parent (the roots when it is null), in order.
-- name: CategorySiblingIDs :many
select id from categories
where parent_id is not distinct from sqlc.narg(parent_id)
order by position, id;

-- name: NextCategoryPosition :one
select coalesce(max(position) + 1, 0)::integer from categories
where parent_id is not distinct from sqlc.narg(parent_id);

-- name: InsertCategory :one
insert into categories (id, name, parent_id, position)
values ($1, $2, $3, $4)
returning *;

-- The versioned rename. No row comes back when the id is unknown or the
-- version is stale; the handler then asks CategoryExists to tell them apart.
-- name: RenameCategory :one
update categories set
  name = sqlc.arg(name),
  version = version + 1,
  updated_at = now()
where id = sqlc.arg(id) and version = sqlc.arg(version)
returning *;

-- The versioned move. Same outcome rule as RenameCategory.
-- name: MoveCategory :one
update categories set
  parent_id = sqlc.narg(parent_id),
  position = sqlc.arg(position),
  version = version + 1,
  updated_at = now()
where id = sqlc.arg(id) and version = sqlc.arg(version)
returning *;

-- Writes the order of a list of siblings: ids[i] gets position i. Only rows
-- whose position changes are written, and nothing else about them.
-- name: SetCategoryPositions :exec
update categories c
set position = (u.ord - 1)::integer
from unnest(sqlc.arg(ids)::uuid[]) with ordinality as u(id, ord)
where c.id = u.id and c.position <> (u.ord - 1)::integer;

-- name: CategoryExists :one
select exists (select 1 from categories where id = $1);

-- name: DeleteCategory :one
delete from categories where id = $1
returning *;
