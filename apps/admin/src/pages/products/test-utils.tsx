import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { vi } from "vitest";
import App from "../../App";
import type { installFakeApi } from "../../test/fake-api";

// What the product page tests share.

export type Api = ReturnType<typeof installFakeApi>;

export function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

export function location() {
  return window.location.pathname + window.location.search;
}

// Moves the fake clock in small steps, so Refine's timers and React get to run
// in between.
export async function advance(ms: number) {
  for (let left = ms; left > 0; left -= 100) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.min(100, left));
    });
  }
}

export function type(field: HTMLElement, value: string) {
  fireEvent.change(field, { target: { value } });
}

// The list requests the page has sent, as their query parameters.
export function listCalls(api: Api) {
  return api.calls
    .filter((call) => call.method === "GET")
    .filter((call) => /^\/api\/v1\/products(\?|$)/.test(call.path))
    .map((call) => new URL(call.path, "http://fake.test").searchParams);
}

export function filtersOf(params: URLSearchParams): unknown {
  return JSON.parse(params.get("filters") ?? "[]");
}

// The product PATCH requests, as sent.
export function patches(api: Api, id: string) {
  return api.called(`PATCH /api/v1/products/${id}`);
}

export function patchBody(api: Api, id: string, n = 0) {
  return patches(api, id)[n]?.body as Record<string, unknown>;
}

// Picks an option of an open Ant Design Select by its title.
export async function pickOption(label: string) {
  const option = await waitFor(() => {
    const found = document.querySelector(
      `.ant-select-item-option[title="${label}"]`,
    );
    expect(found, `option ${label}`).not.toBeNull();
    return found!;
  });
  fireEvent.click(option);
}

// Picks a node of an open TreeSelect by its name.
export async function pickTreeNode(name: string) {
  const title = await waitFor(() => {
    const found = [...document.querySelectorAll(".ant-select-tree-title")].find(
      (el) => el.textContent === name,
    );
    expect(found, `tree node ${name}`).toBeDefined();
    return found!;
  });
  fireEvent.click(title);
}

export function openSelect(element: HTMLElement) {
  fireEvent.mouseDown(element);
}

export async function waitForText(text: string) {
  return screen.findByText(text);
}
