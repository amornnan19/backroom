import { existsSync, readFileSync } from "node:fs";
import { render, screen, within } from "@testing-library/react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
  type Mock,
} from "vitest";
import App from "./App";

function renderAt(path: string) {
  window.history.pushState({}, "", path);
  return render(<App />);
}

describe("App", () => {
  let imageStub: Mock<(src: string) => void>;

  beforeEach(() => {
    // Any attempt to reach the network fails the test that made it.
    vi.stubGlobal(
      "fetch",
      vi.fn(() => {
        throw new Error("fetch must not be called");
      }),
    );
    // Refine's telemetry sends its request through `new Image().src`.
    imageStub = vi.fn<(src: string) => void>();
    vi.stubGlobal(
      "Image",
      class {
        set src(value: string) {
          imageStub(value);
        }
      },
    );
    vi.stubGlobal("navigator", {
      ...window.navigator,
      sendBeacon: vi.fn(() => {
        throw new Error("sendBeacon must not be used");
      }),
    });
    vi.stubGlobal(
      "XMLHttpRequest",
      vi.fn(() => {
        throw new Error("XMLHttpRequest must not be used");
      }),
    );
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("renders the layout title and the dashboard heading at /", async () => {
    renderAt("/");

    expect(
      await screen.findByRole("heading", { name: "Dashboard" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("heading", { name: "Backroom" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Nothing here yet.")).toBeInTheDocument();
  });

  it("renders the error page, not the dashboard, for an unknown path", async () => {
    renderAt("/no-such-page");

    expect(
      await screen.findByText("Sorry, the page you visited does not exist."),
    ).toBeInTheDocument();
    expect(
      screen.queryByRole("heading", { name: "Dashboard" }),
    ).not.toBeInTheDocument();
  });

  it("makes no network request on mount", async () => {
    const fetchStub = vi.mocked(fetch);
    renderAt("/");

    await screen.findByRole("heading", { name: "Dashboard" });
    expect(fetchStub).not.toHaveBeenCalled();
    expect(XMLHttpRequest).not.toHaveBeenCalled();
    expect(imageStub).not.toHaveBeenCalled();
    expect(navigator.sendBeacon).not.toHaveBeenCalled();
  });

  it("labels the menu item Dashboard, not Dashboards", async () => {
    renderAt("/");

    const menu = await screen.findByRole("menu");
    expect(within(menu).getByText("Dashboard")).toBeInTheDocument();
    expect(within(menu).queryByText("Dashboards")).not.toBeInTheDocument();
  });

  it("has one header landmark and one main landmark holding the page", async () => {
    renderAt("/");

    await screen.findByRole("heading", { name: "Dashboard" });
    expect(screen.getAllByRole("banner")).toHaveLength(1);
    const main = screen.getByRole("main");
    expect(screen.getAllByRole("main")).toHaveLength(1);
    expect(
      within(main).getByRole("heading", { name: "Dashboard" }),
    ).toBeInTheDocument();
  });

  it("links the favicon from index.html", () => {
    const html = readFileSync("index.html", "utf8");
    expect(html).toContain(
      '<link rel="icon" type="image/svg+xml" href="/favicon.svg" />',
    );
    expect(existsSync("public/favicon.svg")).toBe(true);
  });
});
