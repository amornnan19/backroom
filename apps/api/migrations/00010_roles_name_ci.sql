-- +goose Up
-- Names differ by case only are the same name to a person choosing a role.
create unique index roles_name_lower_key on roles (lower(name));

-- +goose Down
drop index roles_name_lower_key;
