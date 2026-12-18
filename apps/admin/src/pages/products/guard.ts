import { useWarnAboutChange } from "@refinedev/core";
import { useCallback, useEffect, useState } from "react";
import { flushSync } from "react-dom";
import { isRequestError } from "../../api/errors";

// Asks before the page is left (Refine's `UnsavedChangesNotifier`, mounted in
// `App.tsx`: a confirmation for in-app navigation, and the browser's own
// question for a reload or a closed tab) while `active` is true.
export function useLeaveGuard(active: boolean) {
  const { setWarnWhen } = useWarnAboutChange();
  useEffect(() => {
    setWarnWhen?.(active);
    return () => setWarnWhen?.(false);
  }, [active, setWarnWhen]);
}

// Whether the session has ended: a request answered 401 and Refine is about to
// navigate to the login page. Refine's navigation is a push, and the leave
// prompt patches push, so a "Cancel" on it would drop the sign-out; a page
// passes `!ended` into `useLeaveGuard`.
//
// Refine hands the error to its auth provider before the call that failed
// rejects, and the navigation follows within the same run of microtasks, so
// `markEnded` has to run first and renders at once (`flushSync`). The only
// hook Refine offers at that point is the `errorNotification` function of the
// request, which it calls right after the hand-off (`mutationOptions.onError`
// replaces Refine's own handler and would stop the sign-out).
export function useSessionEnded() {
  const [ended, setEnded] = useState(false);
  const markEnded = useCallback(() => {
    flushSync(() => setEnded(true));
  }, []);
  // For `errorNotification`: shows nothing.
  const watch = useCallback(
    (error: unknown): false => {
      if (isRequestError(error) && error.statusCode === 401) {
        markEnded();
      }
      return false;
    },
    [markEnded],
  );
  return { ended, markEnded, watch };
}
