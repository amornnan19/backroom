import { Checkbox, Typography } from "antd";
import { Icon, lockPath } from "../../icons";
import { useId } from "react";
import type { PermissionResource } from "../../api";
import {
  actionLabel,
  otherActions,
  permissionOf,
  resourceLabel,
  standardActions,
} from "./catalogue";

// The id of the paragraph above the matrix that says what a lock means.
export const lockedLegendId = "role-locked-legend";

export function LockIcon() {
  return <Icon path={lockPath} outline className="backroom-lock" />;
}

type Props = {
  catalogue: PermissionResource[];
  selected: Set<string>;
  // The permissions the user holds themselves (`global_permissions`): only
  // these can be added to a role. One the role has but the user does not hold
  // can be taken away, and then cannot be put back.
  held: Set<string>;
  disabled: boolean;
  phone: boolean;
  onChange: (next: Set<string>) => void;
};

// A cell is locked while it is unchecked and not the user's to grant.
function lockedIn(permission: string, props: Props): boolean {
  return !props.held.has(permission) && !props.selected.has(permission);
}

export function hasLockedCell(
  catalogue: PermissionResource[],
  selected: Set<string>,
  held: Set<string>,
): boolean {
  return catalogue.some((resource) =>
    resource.actions.some((action) => {
      const permission = permissionOf(resource.resource, action);
      return !held.has(permission) && !selected.has(permission);
    }),
  );
}

function withPermission(
  selected: Set<string>,
  permission: string,
  on: boolean,
): Set<string> {
  const next = new Set(selected);
  if (on) {
    next.add(permission);
  } else {
    next.delete(permission);
  }
  return next;
}

// The cells of a row the user may change: every one that is not locked.
function openCells(resource: PermissionResource, props: Props): string[] {
  return resource.actions
    .map((action) => permissionOf(resource.resource, action))
    .filter((permission) => !lockedIn(permission, props));
}

function Cell({
  resource,
  action,
  props,
  showLabel,
}: {
  resource: string;
  action: string;
  props: Props;
  showLabel: boolean;
}) {
  const permission = permissionOf(resource, action);
  const locked = lockedIn(permission, props);
  const name = `${resourceLabel(resource)}: ${actionLabel(action)}`;
  return (
    <span className="backroom-matrix-cell">
      <Checkbox
        className="backroom-matrix-check"
        aria-label={name}
        aria-describedby={locked ? lockedLegendId : undefined}
        checked={props.selected.has(permission)}
        disabled={locked || props.disabled}
        onChange={(event) =>
          props.onChange(
            withPermission(props.selected, permission, event.target.checked),
          )
        }
      >
        {showLabel ? actionLabel(action) : null}
      </Checkbox>
      {locked ? (
        <span className="backroom-locked">
          <LockIcon />
          <span className="backroom-visually-hidden">Locked</span>
        </span>
      ) : null}
    </span>
  );
}

function AllCell({
  resource,
  props,
}: {
  resource: PermissionResource;
  props: Props;
}) {
  const open = openCells(resource, props);
  const everyCell = resource.actions.map((action) =>
    permissionOf(resource.resource, action),
  );
  const all = everyCell.filter((permission) => props.selected.has(permission));
  const grantableOn = open.filter((permission) =>
    props.selected.has(permission),
  );
  // Ticked only when the whole row is: a locked cell that is off keeps it
  // half-ticked however many of the others are on.
  const checked = everyCell.length > 0 && all.length === everyCell.length;
  // A click turns the grantable cells off when every one is on, else on.
  const turnOff = open.length > 0 && grantableOn.length === open.length;
  return (
    <Checkbox
      className="backroom-matrix-check"
      aria-label={`${resourceLabel(resource.resource)}: All`}
      checked={checked}
      indeterminate={all.length > 0 && !checked}
      disabled={open.length === 0 || props.disabled}
      onChange={() => {
        const next = new Set(props.selected);
        for (const permission of open) {
          if (turnOff) {
            next.delete(permission);
          } else {
            next.add(permission);
          }
        }
        props.onChange(next);
      }}
    >
      {props.phone ? "All" : null}
    </Checkbox>
  );
}

// The permissions of a role as a table: a row a resource, a column an action,
// the named actions of a resource together in the last one. A cell the
// resource has no permission for is empty. On a phone each resource is a
// labelled group instead, so nothing scrolls sideways.
export function PermissionMatrix(props: Props) {
  if (props.phone) {
    return (
      <div className="backroom-matrix-groups">
        <Typography.Text strong>Permissions</Typography.Text>
        {props.catalogue.map((resource) => (
          <PhoneGroup
            key={resource.resource}
            resource={resource}
            props={props}
          />
        ))}
      </div>
    );
  }
  return (
    <table className="backroom-matrix">
      <caption>Permissions</caption>
      <thead>
        <tr>
          <th scope="col">Resource</th>
          <th scope="col">All</th>
          {standardActions.map((action) => (
            <th key={action} scope="col">
              {actionLabel(action)}
            </th>
          ))}
          <th scope="col">Other</th>
        </tr>
      </thead>
      <tbody>
        {props.catalogue.map((resource) => (
          <tr key={resource.resource}>
            <th scope="row">{resourceLabel(resource.resource)}</th>
            <td>
              <AllCell resource={resource} props={props} />
            </td>
            {standardActions.map((action) => (
              <td key={action}>
                {resource.actions.includes(action) ? (
                  <Cell
                    resource={resource.resource}
                    action={action}
                    props={props}
                    showLabel={false}
                  />
                ) : null}
              </td>
            ))}
            <td>
              <div className="backroom-matrix-other">
                {otherActions(resource).map((action) => (
                  <Cell
                    key={action}
                    resource={resource.resource}
                    action={action}
                    props={props}
                    showLabel
                  />
                ))}
              </div>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

function PhoneGroup({
  resource,
  props,
}: {
  resource: PermissionResource;
  props: Props;
}) {
  const label = useId();
  return (
    <div role="group" aria-labelledby={label} className="backroom-matrix-group">
      <Typography.Text strong id={label}>
        {resourceLabel(resource.resource)}
      </Typography.Text>
      <div className="backroom-matrix-group-cells">
        <AllCell resource={resource} props={props} />
        {resource.actions.map((action) => (
          <Cell
            key={action}
            resource={resource.resource}
            action={action}
            props={props}
            showLabel
          />
        ))}
      </div>
    </div>
  );
}
