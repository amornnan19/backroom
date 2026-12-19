import { Form } from "antd";
import { useEffect, useState } from "react";
import type { RequestError } from "../../api/http";
import {
  changedPaths,
  sortServerErrors,
  validate,
  valueAt,
  type FormValues,
} from "./model";

// A message the API gave for a field, shown while the field still holds what
// was sent: changing it, or sending again, is what takes the message away.
// (Ant Design never re-validates a field that has no `rules`, so a message put
// on one by hand would otherwise stay for good.)
type Reported = { path: string; message: string; sent: string };

// What the create and the edit page share: the form's values as state, which
// fields the user has touched, and the errors to show. The errors are drawn
// from `validate` and from what the API said, not from Ant Design's rules,
// so a rule the screen and the saving code both need is written once.
export function useProductForm(
  initial: FormValues,
  mode: "create" | "edit",
  // The user may see and write the cost price (`products:view_cost`). When
  // not, the form's cost price does not count, whatever it holds.
  canCost = true,
) {
  const [form] = Form.useForm<FormValues>();
  const [values, setValues] = useState<FormValues>(initial);
  // A file is on its way to the API: the product cannot be saved meanwhile.
  const [uploading, setUploading] = useState(false);
  const [touched, setTouched] = useState<ReadonlySet<string>>(new Set());
  // Set by a create that was tried: every error is shown from then on.
  const [attempted, setAttempted] = useState(false);
  const [reported, setReported] = useState<Reported[]>([]);
  // What the API said that has no field on screen.
  const [rest, setRest] = useState<string[]>([]);

  // Bumped when the first error should take focus: the error is drawn by the
  // render that follows, so focusing waits for it.
  const [focusTick, setFocusTick] = useState(0);
  useEffect(() => {
    if (focusTick > 0) {
      document
        .querySelector<HTMLElement>(
          "form .ant-form-item-has-error input:not([type=hidden])",
        )
        ?.focus();
    }
  }, [focusTick]);

  const problems = validate(
    canCost ? values : { ...values, cost_price: undefined },
  );

  // Reads the form's store again, after the user typed or the page changed a
  // field itself.
  function sync() {
    const next = form.getFieldsValue(true) as FormValues;
    const changed = changedPaths(values, next);
    if (changed.length > 0) {
      setTouched((current) => new Set([...current, ...changed]));
    }
    setValues(next);
    return next;
  }

  function visible(path: string): boolean {
    if (mode === "edit" || attempted || touched.has(path)) {
      return true;
    }
    // A price difference is checked against the price.
    return /^variants\..+\.price_delta$/.test(path) && touched.has("price");
  }

  // The message to show under a field, if any.
  function error(path: string): string | undefined {
    const own = problems[path];
    if (own !== undefined && visible(path)) {
      return own;
    }
    return reported.find(
      (item) => item.path === path && valueAt(values, path) === item.sent,
    )?.message;
  }

  // Puts a 422 on the fields it names. `keys[n]` is the row that was sent as
  // `variants[n]`. Returns what could not be put on a field.
  function report(failure: RequestError, sent: FormValues, keys: string[]) {
    const { fields, rest: elsewhere } = sortServerErrors(failure, keys);
    setReported(
      Object.entries(fields).map(([path, message]) => ({
        path,
        message,
        sent: valueAt(sent, path) ?? "",
      })),
    );
    setRest(elsewhere);
    return Object.keys(fields).length + elsewhere.length > 0;
  }

  function clearReported() {
    setReported([]);
    setRest([]);
  }

  // The first field with an error takes focus, so a keyboard or screen reader
  // user lands on it.
  function focusFirstError() {
    setFocusTick((tick) => tick + 1);
  }

  return {
    form,
    values,
    uploading,
    setUploading,
    problems,
    valid: Object.keys(problems).length === 0,
    sync,
    error,
    report,
    rest,
    setRest,
    clearReported,
    hasReported: reported.length > 0,
    // A create was tried: show every error from now on.
    attempt: () => setAttempted(true),
    focusFirstError,
  };
}
