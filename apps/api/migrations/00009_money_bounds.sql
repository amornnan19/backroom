-- +goose Up
-- The API refuses an amount above 99 999 999 999 satang with a 422; these keep
-- a write that bypasses it from storing a value the admin app cannot show.
alter table products add constraint products_price_max check (price <= 99999999999);
alter table products add constraint products_cost_price_max check (cost_price <= 99999999999);
alter table product_variants add constraint product_variants_price_delta_max
    check (price_delta between -99999999999 and 99999999999);

-- +goose Down
alter table product_variants drop constraint product_variants_price_delta_max;
alter table products drop constraint products_cost_price_max;
alter table products drop constraint products_price_max;
