-- +goose Up
-- `position` becomes a 0-based index among siblings (the categories that share
-- a parent). Until now the seed numbered it across the whole table. Ordered by
-- the old position, then id, so the order the rows had is kept.
update categories c
set position = r.pos
from (
    select id, (row_number() over (partition by parent_id order by position, id) - 1)::integer as pos
    from categories
) r
where c.id = r.id and c.position <> r.pos;

-- No unique constraint on (parent_id, position): a move rewrites several
-- siblings in one statement, and the API keeps the lists contiguous under its
-- advisory lock (internal/categories).
alter table categories add constraint categories_position_check check (position >= 0);

-- +goose Down
alter table categories drop constraint categories_position_check;
