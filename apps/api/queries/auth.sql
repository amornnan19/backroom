-- name: GetStaffByEmail :one
select id, email, name, password_hash, is_active, locale
from staff where lower(email) = $1;

-- name: GetStaff :one
select id, email, name, password_hash, is_active, locale
from staff where id = $1;

-- name: SetStaffPasswordHash :exec
update staff set password_hash = $2, updated_at = now(), version = version + 1
where id = $1;

-- Replaces the hash only while it is still the one that was verified, so a
-- slow rehash cannot overwrite a password changed in the meantime. 0 rows: the
-- hash moved on (another login rehashed first, or the password changed).
-- name: RehashStaffPassword :execrows
update staff set password_hash = @new_hash, updated_at = now(), version = version + 1
where id = @id and password_hash = @old_hash;

-- name: UpdateStaffProfile :exec
update staff
set name = coalesce(sqlc.narg('name'), name),
    locale = coalesce(sqlc.narg('locale'), locale),
    updated_at = now(), version = version + 1
where id = @id;

-- name: ListStaffBranches :many
select b.id, b.code, b.name, r.name as role
from staff_branches sb
join branches b on b.id = sb.branch_id
join roles r on r.id = sb.role_id
where sb.staff_id = $1 and b.is_active
order by b.code;

-- name: GetStaffBranchRole :one
select r.name as role, r.permissions
from staff_branches sb
join branches b on b.id = sb.branch_id
join roles r on r.id = sb.role_id
where sb.staff_id = $1 and sb.branch_id = $2 and b.is_active;

-- Taken first in the transaction that creates a session: a password change or
-- reset updates this row, so it is serialised against a login that verified the
-- old password.
-- name: LockStaffForShare :one
select password_hash, is_active from staff where id = $1 for share;

-- name: CreateSession :exec
insert into sessions (id, staff_id, token_hash, csrf_token, created_at, last_seen_at, expires_at, ip, user_agent)
values ($1, $2, $3, $4, $5, $5, $6, $7, $8);

-- name: GetSessionByTokenHash :one
select s.id, s.staff_id, s.csrf_token, s.last_seen_at, s.expires_at, st.is_active as staff_active
from sessions s
join staff st on st.id = s.staff_id
where s.token_hash = $1;

-- name: TouchSession :exec
update sessions set last_seen_at = $2 where id = $1;

-- name: DeleteSession :exec
delete from sessions where id = $1;

-- name: DeleteStaleSessionsForStaff :exec
delete from sessions where staff_id = $1 and (expires_at <= $2 or last_seen_at <= $3);

-- name: DeleteOtherSessions :exec
delete from sessions where staff_id = $1 and id <> $2;

-- name: DeleteStaffSessions :exec
delete from sessions where staff_id = $1;

-- Creates the row when it is missing and locks it either way, in one
-- statement: the conflict branch takes the row lock, and PostgreSQL retries
-- when the row was deleted meanwhile. Two statements (insert, then select for
-- update) left a gap in which a release or the cleanup could delete the row.
-- name: ReserveThrottleRow :one
insert into login_throttle (key, failures, window_started_at) values ($1, 0, $2)
on conflict (key) do update set key = excluded.key
returning key, failures, window_started_at, locked_until;

-- name: SaveThrottleRow :exec
update login_throttle set failures = $2, window_started_at = $3, locked_until = $4
where key = $1;

-- name: DeleteThrottleKey :exec
delete from login_throttle where key = $1;

-- Gives back one attempt. A lock set because this very attempt reached the
-- limit goes with it: below the limit the key is not locked.
-- name: RefundThrottleKey :exec
update login_throttle
set failures = greatest(failures - 1, 0),
    locked_until = case when greatest(failures - 1, 0) < @max_failures::integer then null else locked_until end
where key = @key;

-- At most 500 rows per call. skip locked: a row another attempt is working on
-- is left for later, so this cleanup can never wait on it and deadlock with it.
-- An inviter key counts over an hour, not the usual window, so it is kept until
-- invite_horizon.
-- name: DeleteStaleThrottleRows :exec
delete from login_throttle where login_throttle.key in (
    select t.key from login_throttle t
    where t.window_started_at <= sqlc.arg(window_started_at)
      and (t.locked_until is null or t.locked_until <= sqlc.arg(locked_until))
      and (t.key not like 'inviter:%' or t.window_started_at <= sqlc.arg(invite_horizon)::timestamptz)
    limit 500
    for update skip locked
);

-- name: CreatePasswordReset :exec
insert into password_resets (id, staff_id, token_hash, created_at, expires_at)
values ($1, $2, $3, $4, $5);

-- name: DeleteOpenPasswordResets :exec
delete from password_resets where staff_id = $1 and (used_at is null or expires_at <= $2);

-- name: GetPasswordResetForUpdate :one
select pr.id, pr.staff_id, pr.expires_at, pr.used_at, s.email, s.is_active as staff_active
from password_resets pr
join staff s on s.id = pr.staff_id
where pr.token_hash = $1
for update of pr;

-- name: MarkPasswordResetUsed :execrows
update password_resets set used_at = $2 where id = $1 and used_at is null;

-- A plain read, before anything is hashed: the email of the member a live reset
-- token belongs to. No row: the token is unknown, used or expired, or the
-- member is inactive. GetPasswordResetForUpdate stays the source of truth.
-- name: GetLivePasswordResetEmail :one
select s.email
from password_resets pr
join staff s on s.id = pr.staff_id
where pr.token_hash = $1 and pr.used_at is null and pr.expires_at > $2 and s.is_active;
