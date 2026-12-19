import {
  useApiUrl,
  useCustom,
  useCustomMutation,
  useGetIdentity,
  useList,
  useUpdate,
  type BaseRecord,
} from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Form,
  Input,
  Select,
  Space,
  Switch,
  Typography,
} from "antd";
import { useRef, useState } from "react";
import { useNavigate } from "react-router";
import type {
  Assignment,
  Branch,
  Me,
  Role,
  StaffAssignment,
  StaffMember,
  StaffUpdate,
} from "../../api";
import {
  failureMessage,
  isRequestError,
  rawFieldMessage,
  sentence,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { useLeaveGuard, useSessionEnded } from "../products/guard";
import { Confirm } from "./confirm";

const maxName = 100;
const conflictMessage = "record was changed by someone else";

function asRequestError(error: unknown): RequestError {
  return isRequestError(error)
    ? error
    : { statusCode: 0, message: "Network error" };
}

// What a refusal of an assignment says, in the user's words.
function assignmentProblem(error: RequestError, who: string): string {
  if (error.statusCode === 403 && error.message === "forbidden") {
    return "You cannot manage staff in this branch.";
  }
  if (error.statusCode === 404) {
    return "This assignment no longer exists.";
  }
  if (error.statusCode === 422) {
    const raw = rawFieldMessage(error, "role_id");
    switch (raw) {
      case "holds a permission you do not hold":
        return `${who} holds a permission you do not hold, so you cannot change this.`;
      case "grants a permission you do not hold":
        return "This role grants a permission you do not hold.";
      case "you cannot change your own role":
        return "You cannot change your own role.";
      case "would leave nobody able to manage roles and staff":
        return "This change would leave nobody able to manage roles and staff.";
      case "does not exist":
        return "This role no longer exists.";
      case undefined:
        break;
      default:
        return sentence(raw);
    }
  }
  return failureMessage(error, "Could not save the change. Try again.");
}

// What a refusal of the activation switch says.
function activationProblem(error: RequestError, who: string): string {
  if (error.statusCode === 403 && error.message === "forbidden") {
    return "You cannot manage staff here.";
  }
  if (error.statusCode === 404) {
    return "This person no longer exists.";
  }
  if (error.statusCode === 422) {
    switch (rawFieldMessage(error, "is_active")) {
      case "you cannot deactivate yourself":
        return "You cannot deactivate yourself.";
      case "holds a permission you do not hold":
        return `${who} holds a permission you do not hold, so you cannot change this.`;
      case "would leave nobody able to manage roles and staff":
        return "This change would leave nobody able to manage roles and staff.";
    }
  }
  return failureMessage(error, "Could not save the change. Try again.");
}

// Why an assignment is shown as text, in one sentence.
function notEditable(row: StaffAssignment, who: string): string {
  switch (row.reason) {
    case "self":
      return "You cannot change your own role.";
    case "holds_more":
      return `${who} holds a permission you do not hold.`;
    default:
      return "You cannot manage staff in this branch.";
  }
}

// The form of a staff member: a name, whether they are active, and the role
// they hold in each branch. Every assignment change is one request of its own.
export function StaffEditor({
  member,
  reload,
}: {
  member: StaffMember;
  reload: () => Promise<void>;
}) {
  const apiUrl = useApiUrl();
  const navigate = useNavigate();
  const branchPath = useBranchPath();
  const { notification } = AntdApp.useApp();
  const session = useSessionEnded();
  const { data: me } = useGetIdentity<Me>();
  const own = me?.id === member.id;
  const { mutateAsync: update } = useUpdate<
    StaffMember,
    RequestError,
    StaffUpdate
  >();
  const { mutateAsync: send } = useCustomMutation<Assignment, RequestError>();

  // The last version of the member the server confirmed: what the form is
  // compared with, and the `version` the next save sends.
  const [saved, setSaved] = useState(member);
  const [name, setName] = useState(member.name);
  const [nameProblem, setNameProblem] = useState<string>();
  const [saving, setSaving] = useState(false);
  const [switching, setSwitching] = useState(false);
  const [deactivating, setDeactivating] = useState(false);
  const [activeProblem, setActiveProblem] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const [reloading, setReloading] = useState(false);
  const sending = useRef(false);
  // Another person changed this one: whatever was reported as saved is no
  // longer news, so its notification goes.
  function showConflict() {
    notification.destroy("staff-saved");
    notification.destroy("staff-active");
    setConflict(true);
  }
  useLeaveGuard(name !== saved.name && !session.ended);

  // The assignments, each with its own pending state and refusal.
  const [rows, setRows] = useState<StaffAssignment[]>(member.branches);
  const [pending, setPending] = useState<Record<string, boolean>>({});
  const [problems, setProblems] = useState<Record<string, string>>({});
  const [removing, setRemoving] = useState<StaffAssignment>();
  const [addBranch, setAddBranch] = useState<string>();
  const [addRole, setAddRole] = useState<string>();

  const { query: rolesQuery, result: rolesResult } = useList<
    Role,
    RequestError
  >({
    resource: "roles",
    pagination: { pageSize: 100 },
    sorters: [{ field: "name", order: "asc" }],
    queryOptions: { retry: false },
    errorNotification: false,
  });
  const branchesQuery = useCustom<BaseRecord, RequestError>({
    url: `${apiUrl}/branches`,
    method: "get",
    queryOptions: { retry: false },
    errorNotification: false,
  }).query;
  const roles = rolesResult?.data ?? [];
  const allBranches =
    (branchesQuery.data?.data as unknown as Branch[] | undefined) ?? [];
  const free = allBranches.filter(
    (branch) =>
      branch.is_active && !rows.some((r) => r.branch.id === branch.id),
  );

  const frozen = conflict || saving || switching;

  async function save() {
    if (sending.current) {
      return;
    }
    const trimmed = name.trim();
    setNameProblem(undefined);
    if (trimmed === "") {
      setNameProblem("Name is required.");
      return;
    }
    if ([...trimmed].length > maxName) {
      setNameProblem(`Name must be at most ${maxName} characters.`);
      return;
    }
    sending.current = true;
    setSaving(true);
    try {
      const response = await update({
        resource: "staff",
        id: saved.id,
        values: { version: saved.version, name: trimmed },
        mutationMode: "pessimistic",
        invalidates: ["list", "many"],
        successNotification: false,
        errorNotification: session.watch,
      });
      setSaved(response.data);
      setName(response.data.name);
      notification.success({ key: "staff-saved", message: "Changes saved." });
    } catch (error) {
      const failure = asRequestError(error);
      if (failure.statusCode === 401) {
        session.markEnded();
      } else if (
        failure.statusCode === 409 &&
        failure.message === conflictMessage
      ) {
        showConflict();
      } else if (
        failure.statusCode === 422 &&
        rawFieldMessage(failure, "name")
      ) {
        setNameProblem(sentence(rawFieldMessage(failure, "name") ?? ""));
      } else {
        setNameProblem(activationProblem(failure, saved.name));
      }
    } finally {
      sending.current = false;
      setSaving(false);
    }
  }

  async function setActive(next: boolean) {
    if (sending.current) {
      return;
    }
    sending.current = true;
    setSwitching(true);
    setActiveProblem(undefined);
    try {
      const response = await update({
        resource: "staff",
        id: saved.id,
        values: { version: saved.version, is_active: next },
        mutationMode: "pessimistic",
        invalidates: ["list", "many"],
        successNotification: false,
        errorNotification: session.watch,
      });
      setSaved(response.data);
      notification.success({
        key: "staff-active",
        message: `${response.data.name} ${next ? "reactivated" : "deactivated"}.`,
      });
    } catch (error) {
      const failure = asRequestError(error);
      if (failure.statusCode === 401) {
        session.markEnded();
      } else if (
        failure.statusCode === 409 &&
        failure.message === conflictMessage
      ) {
        showConflict();
      } else {
        setActiveProblem(activationProblem(failure, saved.name));
      }
    } finally {
      sending.current = false;
      setSwitching(false);
      setDeactivating(false);
    }
  }

  async function reloadNow() {
    setReloading(true);
    try {
      await reload();
    } finally {
      setReloading(false);
    }
  }

  function startRow(branchId: string) {
    setPending((p) => ({ ...p, [branchId]: true }));
    setProblems((p) => {
      const rest = { ...p };
      delete rest[branchId];
      return rest;
    });
  }

  function endRow(branchId: string, problem?: string) {
    setPending((p) => {
      const rest = { ...p };
      delete rest[branchId];
      return rest;
    });
    if (problem !== undefined) {
      setProblems((p) => ({ ...p, [branchId]: problem }));
    }
  }

  // The failure of an assignment request; a 401 ends the session instead.
  function rowFailed(branchId: string, error: unknown) {
    const failure = asRequestError(error);
    endRow(
      branchId,
      failure.statusCode === 401
        ? undefined
        : assignmentProblem(failure, saved.name),
    );
    if (failure.statusCode === 401) {
      session.markEnded();
    }
  }

  async function assign(branch: Branch, roleId: string, adding: boolean) {
    startRow(branch.id);
    try {
      const response = await send({
        url: `${apiUrl}/staff/${saved.id}/branches/${branch.id}`,
        method: "put",
        values: { role_id: roleId },
        successNotification: false,
        errorNotification: false,
      });
      const role = roles.find((r) => r.id === roleId);
      const result = response.data;
      const next: StaffAssignment = {
        branch,
        role: { id: result.role.id, name: role?.name ?? result.role.name },
        version: result.version,
        editable: true,
        reason: null,
      };
      setRows((list) =>
        adding
          ? [...list, next].sort((a, b) =>
              a.branch.code.localeCompare(b.branch.code),
            )
          : list.map((r) => (r.branch.id === branch.id ? next : r)),
      );
      endRow(branch.id);
      if (adding) {
        setAddBranch(undefined);
        setAddRole(undefined);
      }
      notification.success({
        key: `assignment-${branch.id}`,
        message: adding ? `Added to ${branch.name}.` : "Role updated.",
      });
    } catch (error) {
      rowFailed(branch.id, error);
    }
  }

  async function remove(row: StaffAssignment) {
    startRow(row.branch.id);
    try {
      await send({
        url: `${apiUrl}/staff/${saved.id}/branches/${row.branch.id}`,
        method: "delete",
        values: {},
        successNotification: false,
        errorNotification: false,
      });
      setRows((list) => list.filter((r) => r.branch.id !== row.branch.id));
      endRow(row.branch.id);
      notification.success({
        key: `assignment-${row.branch.id}`,
        message: `Removed from ${row.branch.name}.`,
      });
    } catch (error) {
      rowFailed(row.branch.id, error);
    } finally {
      setRemoving(undefined);
    }
  }

  const roleOptions = roles.map((role) => ({
    value: role.id,
    label: role.name,
  }));
  const addTarget = free.find((branch) => branch.id === addBranch);

  return (
    <div style={{ maxWidth: 900 }}>
      <Typography.Title level={2} style={{ marginTop: 0, marginBottom: 0 }}>
        {saved.name}
      </Typography.Title>
      <Typography.Paragraph type="secondary" style={{ marginBottom: 16 }}>
        {saved.email}
      </Typography.Paragraph>
      {conflict ? (
        <Alert
          type="warning"
          showIcon
          message="This person was changed by someone else."
          description="Reload to see the latest version. Your unsaved changes will be lost."
          action={
            <Button
              type="primary"
              className="backroom-touch"
              loading={reloading}
              onClick={() => void reloadNow()}
            >
              Reload
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      ) : null}
      <Card>
        <Form
          layout="vertical"
          requiredMark={false}
          onFinish={() => void save()}
        >
          <Form.Item
            label="Name"
            htmlFor="staff-name"
            validateStatus={nameProblem ? "error" : ""}
            help={nameProblem}
          >
            <Input
              id="staff-name"
              value={name}
              maxLength={maxName + 40}
              disabled={frozen}
              onChange={(event) => {
                setName(event.target.value);
                setNameProblem(undefined);
              }}
            />
          </Form.Item>
          <Form.Item label="Email" extra="Email cannot be changed.">
            <Typography.Text>{saved.email}</Typography.Text>
          </Form.Item>
          <Form.Item label="Active" htmlFor="staff-active">
            <Switch
              id="staff-active"
              aria-describedby="staff-active-state"
              checked={saved.is_active}
              loading={switching}
              disabled={own || frozen}
              onChange={(next) =>
                next ? void setActive(true) : setDeactivating(true)
              }
            />
            <Typography.Paragraph
              id="staff-active-state"
              type="secondary"
              style={{ margin: "8px 0 0" }}
            >
              {saved.is_active ? "Can sign in." : "Cannot sign in."}
            </Typography.Paragraph>
            {own ? (
              <Typography.Paragraph
                type="secondary"
                style={{ margin: "4px 0 0" }}
              >
                You cannot deactivate yourself.
              </Typography.Paragraph>
            ) : null}
            {activeProblem ? (
              <Alert
                type="error"
                role="alert"
                showIcon
                message={activeProblem}
                style={{ marginTop: 8 }}
              />
            ) : null}
          </Form.Item>
          <Space>
            <Button
              className="backroom-touch"
              onClick={() => navigate(branchPath("/staff"))}
              disabled={saving}
            >
              Cancel
            </Button>
            <Button
              type="primary"
              htmlType="submit"
              className="backroom-touch"
              loading={saving}
              disabled={frozen}
            >
              Save changes
            </Button>
          </Space>
        </Form>
      </Card>
      <Card title="Branches and roles" style={{ marginTop: 16 }}>
        {rolesQuery.isError || branchesQuery.isError ? (
          <Alert
            type="error"
            showIcon
            message="Could not load the roles or branches."
            action={
              <Button
                className="backroom-touch"
                onClick={() => {
                  void rolesQuery.refetch();
                  void branchesQuery.refetch();
                }}
              >
                Retry
              </Button>
            }
            style={{ marginBottom: 16 }}
          />
        ) : null}
        {rows.length === 0 ? (
          <Typography.Paragraph type="secondary">
            Not in any branch yet.
          </Typography.Paragraph>
        ) : null}
        <ul style={{ listStyle: "none", margin: 0, padding: 0 }}>
          {rows.map((row) => {
            const busy = pending[row.branch.id] === true;
            const problem = problems[row.branch.id];
            return (
              <li
                key={row.branch.id}
                aria-label={`${row.branch.code} ${row.branch.name}`}
                style={{ padding: "8px 0" }}
              >
                <Space wrap align="center">
                  <Typography.Text
                    strong
                    style={{ minWidth: 160, display: "inline-block" }}
                  >
                    {row.branch.code} — {row.branch.name}
                  </Typography.Text>
                  {row.editable ? (
                    <>
                      <Select
                        aria-label={`Role in ${row.branch.name}`}
                        value={row.role.id}
                        options={
                          roleOptions.some((o) => o.value === row.role.id)
                            ? roleOptions
                            : [
                                { value: row.role.id, label: row.role.name },
                                ...roleOptions,
                              ]
                        }
                        style={{ minWidth: 180 }}
                        loading={busy}
                        disabled={busy || conflict}
                        onChange={(roleId) =>
                          void assign(row.branch, roleId, false)
                        }
                      />
                      <Button
                        danger
                        className="backroom-touch"
                        aria-label={`Remove from ${row.branch.name}`}
                        disabled={busy || conflict}
                        onClick={() => setRemoving(row)}
                      >
                        Remove
                      </Button>
                    </>
                  ) : (
                    <Typography.Text>{row.role.name}</Typography.Text>
                  )}
                </Space>
                {row.editable ? null : (
                  <Typography.Paragraph
                    type="secondary"
                    style={{ margin: "4px 0 0" }}
                  >
                    {notEditable(row, saved.name)}
                  </Typography.Paragraph>
                )}
                {problem ? (
                  <Alert
                    type="error"
                    role="alert"
                    showIcon
                    message={problem}
                    style={{ marginTop: 8 }}
                  />
                ) : null}
              </li>
            );
          })}
        </ul>
        {free.length > 0 ? (
          <div style={{ marginTop: 16 }}>
            <Typography.Text strong>Add to a branch</Typography.Text>
            <div style={{ marginTop: 8 }}>
              <Space wrap>
                <Select
                  aria-label="Branch to add"
                  placeholder="Branch"
                  value={addBranch}
                  options={free.map((b) => ({
                    value: b.id,
                    label: `${b.code} — ${b.name}`,
                  }))}
                  style={{ minWidth: 200 }}
                  disabled={
                    own ||
                    conflict ||
                    (addTarget ? pending[addTarget.id] === true : false)
                  }
                  onChange={setAddBranch}
                />
                <Select
                  aria-label="Role to add"
                  placeholder="Role"
                  value={addRole}
                  options={roleOptions}
                  style={{ minWidth: 180 }}
                  disabled={own || conflict}
                  onChange={setAddRole}
                />
                <Button
                  type="primary"
                  className="backroom-touch"
                  disabled={
                    own ||
                    conflict ||
                    !addTarget ||
                    !addRole ||
                    pending[addTarget.id] === true
                  }
                  loading={addTarget ? pending[addTarget.id] === true : false}
                  onClick={() =>
                    addTarget &&
                    addRole &&
                    void assign(addTarget, addRole, true)
                  }
                >
                  Add
                </Button>
              </Space>
            </div>
            {addTarget && problems[addTarget.id] ? (
              <Alert
                type="error"
                role="alert"
                showIcon
                message={problems[addTarget.id]}
                style={{ marginTop: 8 }}
              />
            ) : null}
          </div>
        ) : null}
      </Card>
      <Confirm
        open={deactivating}
        title={`Deactivate ${saved.name}?`}
        description="They are signed out at once and cannot sign in until reactivated."
        action="Deactivate"
        busy={switching}
        onCancel={() => setDeactivating(false)}
        onConfirm={() => void setActive(false)}
      />
      <Confirm
        open={removing !== undefined}
        title={`Remove ${saved.name} from ${removing?.branch.name ?? ""}?`}
        description="They lose the role they hold there."
        action="Remove"
        busy={removing !== undefined && pending[removing.branch.id] === true}
        onCancel={() => setRemoving(undefined)}
        onConfirm={() => removing && void remove(removing)}
      />
    </div>
  );
}
