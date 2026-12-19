import { useCreate, useUpdate, useWarnAboutChange } from "@refinedev/core";
import {
  Alert,
  App as AntdApp,
  Button,
  Card,
  Form,
  Grid,
  Input,
  Skeleton,
  Space,
  Typography,
} from "antd";
import type { InputRef } from "antd";
import { useEffect, useRef, useState } from "react";
import { useNavigate } from "react-router";
import type {
  PermissionResource,
  Role,
  RoleCreate,
  RoleUpdate,
} from "../../api";
import {
  failureMessage,
  isRequestError,
  isUnreachable,
  rawFieldMessage,
  sentence,
  unreachableText,
} from "../../api/errors";
import type { RequestError } from "../../api/http";
import { useBranchPath } from "../../branch";
import { useLeaveGuard, useSessionEnded } from "../products/guard";
import { allPermissions, sameSet, sortedList } from "./catalogue";
import { useMatrixData } from "./data";
import {
  hasLockedCell,
  LockIcon,
  lockedLegendId,
  PermissionMatrix,
} from "./matrix";

const maxName = 60;

// What the API says about permissions, in the user's words.
const permissionProblems: Record<string, string> = {
  "contains a permission you do not hold":
    "This role includes a permission you do not hold.",
  "would leave nobody able to manage roles and staff":
    "This change would leave nobody able to manage roles and staff.",
  "contains an unknown permission": "This role includes an unknown permission.",
};

// Where focus goes after a refusal: the field that is wrong, or the message.
type Refusal = {
  id: number;
  target: "name" | "conflict" | "problem" | "matrix";
};

type Props = {
  // The role being edited; none when creating one.
  role?: Role;
  // Reads the role again and starts the editor over on it; resolves `true`
  // when the session has ended instead.
  reload?: () => Promise<boolean>;
};

// The form of a role: a name and the permission matrix, saved with a button.
export function RoleEditor({ role, reload }: Props) {
  const branchPath = useBranchPath();
  const navigate = useNavigate();
  const { notification } = AntdApp.useApp();
  const phone = Grid.useBreakpoint().sm === false;
  const session = useSessionEnded();
  const { warnWhen } = useWarnAboutChange();
  const data = useMatrixData();
  const { mutateAsync: createRole } = useCreate<
    Role,
    RequestError,
    RoleCreate
  >();
  const { mutateAsync: updateRole } = useUpdate<
    Role,
    RequestError,
    RoleUpdate
  >();

  // The last role the server confirmed: what the form is compared with, and
  // the `version` the next save sends.
  const [saved, setSaved] = useState(role);
  const [name, setName] = useState(role?.name ?? "");
  const [selected, setSelected] = useState(() => new Set(role?.permissions));
  const [saving, setSaving] = useState(false);
  const sending = useRef(false);
  const [nameProblem, setNameProblem] = useState<string>();
  const [matrixProblem, setMatrixProblem] = useState<string>();
  const [problem, setProblem] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const [reloading, setReloading] = useState(false);
  // The role once it has been created: the way to the list is taken after the
  // leave guard is down.
  const [created, setCreated] = useState(false);
  const [refusal, setRefusal] = useState<Refusal>();
  const nameInput = useRef<InputRef>(null);
  const conflictBox = useRef<HTMLDivElement>(null);
  const problemBox = useRef<HTMLDivElement>(null);
  const matrixBox = useRef<HTMLDivElement>(null);

  const changed =
    name !== (saved?.name ?? "") ||
    !sameSet(selected, new Set(saved?.permissions));
  useLeaveGuard(changed && !created && !session.ended);

  // The way to the list is taken once the guard is down: a navigation made in
  // the same breath as the save would still meet it.
  useEffect(() => {
    if (created && !warnWhen) {
      navigate(branchPath("/roles"));
    }
  }, [created, warnWhen, navigate, branchPath]);

  // A refusal is brought into view and focused: on a phone the message can be
  // far from the button that was pressed.
  useEffect(() => {
    if (!refusal) {
      return;
    }
    if (refusal.target === "name") {
      const input = nameInput.current;
      input?.input?.scrollIntoView?.({ block: "center" });
      input?.focus();
      return;
    }
    const box = {
      conflict: conflictBox,
      problem: problemBox,
      matrix: matrixBox,
    }[refusal.target].current;
    box?.scrollIntoView?.({ block: "center" });
    box?.focus();
  }, [refusal]);

  function refuse(target: Refusal["target"]) {
    setRefusal((last) => ({ id: (last?.id ?? 0) + 1, target }));
  }

  const catalogue = data.catalogue;
  const held = data.held;
  const total = catalogue ? allPermissions(catalogue).length : 0;
  const locked =
    catalogue && held ? hasLockedCell(catalogue, selected, held) : false;

  function clearProblems() {
    setNameProblem(undefined);
    setMatrixProblem(undefined);
    setProblem(undefined);
  }

  function fail(error: unknown) {
    const failure: RequestError = isRequestError(error)
      ? error
      : { statusCode: 0, message: "Network error" };
    if (failure.statusCode === 401) {
      session.markEnded();
      return;
    }
    if (
      failure.statusCode === 409 &&
      failure.message === "record was changed by someone else"
    ) {
      setConflict(true);
      refuse("conflict");
      return;
    }
    if (failure.statusCode === 403 && failure.message === "forbidden") {
      setProblem("You do not have permission to change roles.");
      refuse("problem");
      return;
    }
    if (failure.statusCode === 404) {
      setProblem("This role no longer exists.");
      refuse("problem");
      return;
    }
    if (failure.statusCode === 422) {
      const nameError = rawFieldMessage(failure, "name");
      const permissionError = rawFieldMessage(failure, "permissions");
      if (nameError !== undefined) {
        setNameProblem(sentence(nameError));
      }
      if (permissionError !== undefined) {
        setMatrixProblem(
          permissionProblems[permissionError] ?? sentence(permissionError),
        );
      }
      if (nameError !== undefined || permissionError !== undefined) {
        refuse(nameError !== undefined ? "name" : "matrix");
        return;
      }
    }
    setProblem(failureMessage(failure, "Could not save the role. Try again."));
    refuse("problem");
  }

  async function save() {
    if (sending.current) {
      return;
    }
    const trimmed = name.trim();
    clearProblems();
    if (trimmed === "") {
      setNameProblem("Name is required.");
      refuse("name");
      return;
    }
    // Counted in characters, as the API counts them.
    if ([...trimmed].length > maxName) {
      setNameProblem(`Name must be at most ${maxName} characters.`);
      refuse("name");
      return;
    }
    sending.current = true;
    setSaving(true);
    const permissions = sortedList(selected);
    try {
      if (saved) {
        const response = await updateRole({
          resource: "roles",
          id: saved.id,
          values: { version: saved.version, name: trimmed, permissions },
          mutationMode: "pessimistic",
          invalidates: ["list", "many"],
          successNotification: false,
          errorNotification: session.watch,
        });
        const fresh = response.data;
        setSaved(fresh);
        setName(fresh.name);
        setSelected(new Set(fresh.permissions));
        notification.success({ key: "role-saved", message: "Role saved." });
      } else {
        await createRole({
          resource: "roles",
          values: { name: trimmed, permissions },
          invalidates: ["list", "many"],
          successNotification: false,
          errorNotification: session.watch,
        });
        // What was just stored is no unsaved change.
        setSaved({
          id: "",
          name: trimmed,
          permissions,
          staff_count: 0,
          version: 1,
          created_at: "",
          updated_at: "",
        });
        notification.success({ key: "role-saved", message: "Role created." });
        setCreated(true);
      }
    } catch (error) {
      fail(error);
    } finally {
      sending.current = false;
      setSaving(false);
    }
  }

  async function reloadNow() {
    if (!reload) {
      return;
    }
    setReloading(true);
    try {
      await reload();
    } finally {
      setReloading(false);
    }
  }

  function cancel() {
    navigate(branchPath("/roles"));
  }

  const loadFailed =
    data.failure !== undefined && data.failure.statusCode !== 401;
  const ready = catalogue !== undefined && held !== undefined;

  return (
    <div style={{ maxWidth: 1100 }}>
      <Typography.Title level={2} style={{ marginTop: 0 }}>
        {role ? "Edit role" : "New role"}
      </Typography.Title>
      {conflict ? (
        <div ref={conflictBox} tabIndex={-1} className="backroom-refusal">
          <Alert
            type="warning"
            showIcon
            message="This role was changed by someone else."
            description="Reload to see the latest version. Your unsaved changes will be lost."
            action={
              <Button
                size="small"
                type="primary"
                loading={reloading}
                onClick={() => void reloadNow()}
              >
                Reload
              </Button>
            }
            style={{ marginBottom: 16 }}
          />
        </div>
      ) : null}
      {problem ? (
        <div ref={problemBox} tabIndex={-1} className="backroom-refusal">
          <Alert
            type="error"
            showIcon
            message={problem}
            closable
            onClose={() => setProblem(undefined)}
            style={{ marginBottom: 16 }}
          />
        </div>
      ) : null}
      <Card>
        <Form layout="vertical" onFinish={() => void save()} noValidate>
          <Form.Item
            label="Name"
            className="backroom-role-name-gap"
            htmlFor="role-name"
            validateStatus={nameProblem ? "error" : ""}
            help={nameProblem}
          >
            <Input
              ref={nameInput}
              id="role-name"
              value={name}
              maxLength={maxName + 40}
              disabled={saving || conflict}
              onChange={(event) => {
                setName(event.target.value);
                setNameProblem(undefined);
              }}
            />
          </Form.Item>
          {loadFailed ? (
            <Alert
              type="error"
              showIcon
              message={
                isUnreachable(data.failure!)
                  ? unreachableText
                  : data.failure?.statusCode === 403
                    ? "You do not have permission to see roles."
                    : "Could not load the permissions."
              }
              action={
                <Button size="small" onClick={data.retry}>
                  Retry
                </Button>
              }
            />
          ) : !ready ? (
            <div aria-busy="true">
              <Skeleton active paragraph={{ rows: 6 }} />
            </div>
          ) : (
            <>
              {locked ? (
                <Typography.Paragraph type="secondary" id={lockedLegendId}>
                  <LockIcon /> Locked permissions are ones you do not hold
                  yourself, so you cannot grant them.
                </Typography.Paragraph>
              ) : null}
              {matrixProblem ? (
                <div ref={matrixBox} tabIndex={-1} className="backroom-refusal">
                  <Alert
                    type="error"
                    showIcon
                    message={matrixProblem}
                    style={{ marginBottom: 16 }}
                  />
                </div>
              ) : null}
              <PermissionMatrix
                catalogue={catalogue as PermissionResource[]}
                selected={selected}
                held={held}
                phone={phone}
                disabled={saving || conflict}
                onChange={(next) => {
                  setSelected(next);
                  setMatrixProblem(undefined);
                }}
              />
              <Typography.Paragraph
                type="secondary"
                role="status"
                style={{ marginTop: 12 }}
              >
                {selected.size} of {total} permissions selected
              </Typography.Paragraph>
            </>
          )}
          <Space style={{ marginTop: 8 }}>
            <Button onClick={cancel} disabled={saving}>
              Cancel
            </Button>
            <Button
              type="primary"
              htmlType="submit"
              loading={saving}
              disabled={!ready || conflict}
            >
              {role ? "Save changes" : "Create role"}
            </Button>
          </Space>
        </Form>
      </Card>
    </div>
  );
}
