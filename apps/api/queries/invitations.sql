-- name: InsertInvitation :exec
insert into invitations (id, email, name, branch_id, role_id, invited_by, token_hash, expires_at)
values ($1, $2, $3, $4, $5, $6, $7, $8);

-- The invitation as the API shows it. The status is derived.
-- name: GetInvitationView :one
select i.id, i.email, i.name, i.version, i.created_at, i.expires_at, i.accepted_at, i.revoked_at,
       (case when i.accepted_at is not null then 'accepted'
             when i.revoked_at is not null then 'revoked'
             when i.expires_at <= now() then 'expired'
             else 'pending' end)::text as status,
       b.id as branch_id, b.code as branch_code, b.name as branch_name,
       r.id as role_id, r.name as role_name,
       s.id as inviter_id, s.name as inviter_name
from invitations i
join branches b on b.id = i.branch_id
left join roles r on r.id = i.role_id
join staff s on s.id = i.invited_by
where i.id = $1;

-- The row a revoke or a resend works on, locked.
-- name: LockInvitation :one
select i.id, i.branch_id, i.role_id, i.accepted_at, i.revoked_at, i.expires_at, r.permissions
from invitations i
left join roles r on r.id = i.role_id
where i.id = $1
for update of i;

-- name: ReissueInvitation :exec
update invitations
set token_hash = $2, expires_at = $3, updated_at = now(), version = version + 1
where id = $1;

-- name: RevokeInvitation :exec
update invitations set revoked_at = $2, updated_at = now(), version = version + 1
where id = $1;

-- A plain read, before anything is hashed: what a live token invites to. No
-- row: the token is unknown, used, revoked or expired, or its role is gone.
-- name: GetLiveInvitationByToken :one
select i.id, i.email, i.name, b.code as branch_code, b.name as branch_name, r.name as role_name, i.expires_at
from invitations i
join branches b on b.id = i.branch_id
join roles r on r.id = i.role_id
where i.token_hash = $1 and i.accepted_at is null and i.revoked_at is null and i.expires_at > $2;

-- Locked by id, the one the cheap read found; the mark below is what binds the
-- accept to the token it read.
-- name: GetInvitationForAccept :one
select i.id, i.email, i.name, i.branch_id, i.role_id, i.expires_at, i.accepted_at, i.revoked_at,
       b.is_active as branch_active
from invitations i
join branches b on b.id = i.branch_id
where i.id = $1
for update of i;

-- name: MarkInvitationAccepted :execrows
update invitations
set accepted_at = @accepted_at, accepted_staff_id = @accepted_staff_id, updated_at = now(), version = version + 1
where id = @id and token_hash = @token_hash and accepted_at is null and revoked_at is null;

-- Closes every open invitation a member sent: used when they are deactivated.
-- name: RevokeOpenInvitationsBy :exec
update invitations set revoked_at = $2, updated_at = now(), version = version + 1
where invited_by = $1 and accepted_at is null and revoked_at is null;
