import type { RequestError } from "./http";

export function isRequestError(value: unknown): value is RequestError {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as RequestError).statusCode === "number" &&
    typeof (value as RequestError).message === "string"
  );
}

// No answer from the API: the network failed, or a proxy answered for it.
export function isUnreachable(error: RequestError): boolean {
  return error.statusCode === 0 || error.fromApi === false;
}

export const unreachableText =
  "Cannot reach the server. Check your connection.";

// "15 minutes", from a Retry-After in seconds: rounded up, at least one.
export function waitText(retryAfter: number | undefined): string {
  const minutes = Math.max(1, Math.ceil((retryAfter ?? 0) / 60));
  return minutes === 1 ? "1 minute" : `${minutes} minutes`;
}

export function tooManyAttempts(retryAfter: number | undefined): string {
  return `Too many attempts. Try again in ${waitText(retryAfter)}.`;
}

export function tooManyRequests(retryAfter: number | undefined): string {
  return `Too many requests. Try again in ${waitText(retryAfter)}.`;
}

// The API words field messages in lower case without a full stop.
export function sentence(text: string): string {
  const trimmed = text.trim();
  if (trimmed === "") {
    return trimmed;
  }
  const capitalised = trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /[.!?]$/.test(capitalised) ? capitalised : `${capitalised}.`;
}

// The first message the API gave for one field of a 422, as it sent it.
export function rawFieldMessage(
  error: RequestError,
  field: string,
): string | undefined {
  const messages = error.errors?.[field];
  const first = Array.isArray(messages) ? messages[0] : messages;
  return typeof first === "string" ? first : undefined;
}

// The same, as a sentence.
export function fieldMessage(
  error: RequestError,
  field: string,
): string | undefined {
  const first = rawFieldMessage(error, field);
  return first === undefined ? undefined : sentence(first);
}

// What to tell the user about a request that failed in a way the screen has no
// wording of its own for: the API's message for a 403, one sentence for a
// throttle, a busy server or no answer at all, and `fallback` for the rest. A
// 401 never gets here: it ends the session (see the auth provider's `onError`).
export const forbiddenText = "You do not have permission to do this.";

export function failureMessage(error: RequestError, fallback: string): string {
  if (error.statusCode === 403) {
    // The API's refusal for a missing permission is the bare word
    // `forbidden`; say what it means.
    return error.message === "forbidden"
      ? forbiddenText
      : sentence(error.message);
  }
  if (error.statusCode === 429) {
    return tooManyRequests(error.retryAfter);
  }
  if (error.statusCode === 503) {
    return "The server is busy. Try again in a moment.";
  }
  if (isUnreachable(error)) {
    return unreachableText;
  }
  return fallback;
}
