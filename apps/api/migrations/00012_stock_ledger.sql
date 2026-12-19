-- +goose Up

-- Rule 1 of the spec: a stock level always equals the sum of its movements.
-- The database keeps it: an insert into stock_movements moves the level, and
-- nothing else may change a level's on_hand.

-- A database whose levels were typed by hand (the seed before this migration
-- did not, but another tool might have) is repaired before the triggers
-- exist: a pair with movements and no level gets a level, then every pair
-- whose level and ledger differ (a pair whose ledger is negative included)
-- gets an `Opening balance` adjustment for the
-- difference. The down migration does not remove those rows: the ledger is
-- append-only, and they are what makes the ledger true.
insert into stock_levels (branch_id, variant_id, on_hand)
select m.branch_id, m.variant_id, greatest(sum(m.delta), 0)::integer
from stock_movements m
group by m.branch_id, m.variant_id
having sum(m.delta) <> 0
on conflict (branch_id, variant_id) do nothing;

insert into stock_movements (branch_id, variant_id, delta, reason, note)
select l.branch_id, l.variant_id, (l.on_hand - coalesce(m.total, 0))::integer, 'adjustment', 'Opening balance'
from stock_levels l
left join (
    select branch_id, variant_id, sum(delta) as total
    from stock_movements
    group by branch_id, variant_id
) m on m.branch_id = l.branch_id and m.variant_id = l.variant_id
where l.on_hand <> coalesce(m.total, 0);

-- A movement moves its level. The level row is created at 0 first, so a
-- negative delta is judged against the level's CHECKs (on_hand >= 0 and
-- reserved <= on_hand), not against the proposed row of an upsert, which would
-- be refused even when the sum is fine. Two writers racing to create the same
-- level cannot both fail: the insert does nothing for the second.
-- +goose StatementBegin
create function stock_movements_apply() returns trigger
language plpgsql as $$
begin
    insert into stock_levels (branch_id, variant_id)
    values (new.branch_id, new.variant_id)
    on conflict (branch_id, variant_id) do nothing;
    update stock_levels
    set on_hand = on_hand + new.delta, version = version + 1, updated_at = now()
    where branch_id = new.branch_id and variant_id = new.variant_id;
    return null;
end;
$$;
-- +goose StatementEnd

create trigger stock_movements_apply
    after insert on stock_movements
    for each row execute function stock_movements_apply();

-- Only the trigger above may change on_hand. It runs one level below the
-- statement that inserted the movement, so a statement of its own (depth 1)
-- that sets on_hand is refused. A level may still be created at 0, which is
-- how the ledger writer locks a row that does not exist yet. A level's key
-- (branch_id, variant_id) is never changed, at any depth: moving a level to
-- another pair would leave its stock explained by the wrong movements.
-- +goose StatementBegin
create function stock_levels_on_hand_by_ledger() returns trigger
language plpgsql as $$
declare
    before integer := 0;
begin
    if tg_op = 'UPDATE' then
        before := old.on_hand;
        if new.branch_id is distinct from old.branch_id or new.variant_id is distinct from old.variant_id then
            raise exception 'stock_levels.branch_id and variant_id cannot change'
                using errcode = 'check_violation', constraint = 'stock_levels_on_hand_by_ledger';
        end if;
    end if;
    if pg_trigger_depth() = 1 and new.on_hand <> before then
        raise exception 'stock_levels.on_hand is maintained by stock_movements'
            using errcode = 'check_violation', constraint = 'stock_levels_on_hand_by_ledger';
    end if;
    return new;
end;
$$;
-- +goose StatementEnd

create trigger stock_levels_on_hand_by_ledger
    before insert or update of on_hand, branch_id, variant_id on stock_levels
    for each row execute function stock_levels_on_hand_by_ledger();

-- A level is never deleted: there is no route, and a level that is gone while
-- its movements remain would break the rule.
-- +goose StatementBegin
create function stock_levels_no_delete() returns trigger
language plpgsql as $$
begin
    raise exception 'stock_levels is kept: delete is not allowed'
        using errcode = 'restrict_violation';
end;
$$;
-- +goose StatementEnd

create trigger stock_levels_no_delete
    before delete on stock_levels
    for each row execute function stock_levels_no_delete();

-- The rule holds now, or this migration does not finish.
-- +goose StatementBegin
do $$
declare
    broken integer;
begin
    select count(*) into broken
    from stock_levels l
    full join (
        select branch_id, variant_id, sum(delta) as total
        from stock_movements
        group by branch_id, variant_id
    ) m on m.branch_id = l.branch_id and m.variant_id = l.variant_id
    where coalesce(l.on_hand, 0) <> coalesce(m.total, 0);
    if broken > 0 then
        raise exception 'stock_levels disagree with stock_movements for % branch/variant pairs', broken;
    end if;
end;
$$;
-- +goose StatementEnd

-- The movements list is newest first inside a branch (cursor on id).
create index stock_movements_branch_id_id_idx on stock_movements (branch_id, id desc);

-- +goose Down
drop index stock_movements_branch_id_id_idx;
drop trigger stock_levels_no_delete on stock_levels;
drop function stock_levels_no_delete();
drop trigger stock_levels_on_hand_by_ledger on stock_levels;
drop function stock_levels_on_hand_by_ledger();
drop trigger stock_movements_apply on stock_movements;
drop function stock_movements_apply();
