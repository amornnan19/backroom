import {
  cleanup,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { resetSession } from "../../providers/auth-provider";
import { apiError, installFakeApi, prod } from "../../test/fake-api";
import { imageMessages } from "./image-field";
import { autoSaveDelayMs } from "./edit";
import {
  advance,
  location,
  openSelect,
  pickTreeNode,
  patchBody,
  patches,
  renderAt,
  type,
  type Api,
} from "./test-utils";

// The image field of the product form, on the create and on the edit page.
//
// The files reach the field through the real Ant Design `Upload`, by changing
// its file input: rc-upload then calls `beforeUpload` and `customRequest` with
// the arguments it really builds (see the comment at `customRequest` in
// image-field.tsx), and the field's own code is what runs.

const uploads = "POST /api/v1/uploads";
const oxford = prod.oxford;

const png = () =>
  new File([new Uint8Array([137, 80, 78, 71])], "photo.png", {
    type: "image/png",
  });

function fileInput(): HTMLInputElement {
  const input = document.querySelector<HTMLInputElement>("input[type=file]");
  expect(input, "the file input").not.toBeNull();
  return input!;
}

function choose(file: File) {
  fireEvent.change(fileInput(), { target: { files: [file] } });
}

const card = () => screen.getByRole("button", { name: "Upload" });
const thumb = () => screen.queryByRole("img", { name: "Product image" });
const removeButton = () => screen.getByRole("button", { name: "Remove image" });
const replaceButton = () =>
  screen.getByRole("button", { name: "Replace image" });
const sent = (api: Api) => api.called(uploads);

// Ant Design keeps a removed item in the list while it animates out (up to 2 s
// when no animation event comes, as in jsdom).
const removed = () =>
  waitFor(() => expect(thumb()).toBeNull(), { timeout: 3000 });

// An upload the fake API already holds, as a product's image.
function holdUpload(api: Api, n = 1) {
  const id = `0194a8f0-0000-7000-8000-0000000004${n.toString(16).padStart(2, "0")}`;
  api.state.uploads.set(id, { mime: "image/png", size: 4 });
  return { id, url: `/api/v1/uploads/${id}/content` };
}

describe("the image field on a new product", () => {
  let api: Api;
  const box = (name: string) => screen.getByRole("textbox", { name });
  const create = "POST /api/v1/products";

  async function open() {
    renderAt("/products/new");
    await screen.findByRole("heading", { name: "New product" });
  }

  async function fillValid() {
    type(box("Name"), "Polo Shirt");
    type(box("SKU"), "polo-1");
    openSelect(screen.getByRole("combobox", { name: "Category" }));
    await pickTreeNode("Tops");
    type(box("Price"), "1,290.50");
    type(box("Variant 1 SKU"), "polo-1-m");
    type(box("Variant 1 name"), "Polo Shirt M");
  }

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    window.confirm = vi.fn(() => true);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  it("is the first field of Details, with its label, card and hint", async () => {
    await open();

    const group = screen.getByRole("group", { name: "Image" });
    const details = screen.getByRole("heading", { name: "Details" });
    const name = box("Name");
    expect(
      details.compareDocumentPosition(group) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      group.compareDocumentPosition(name) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      screen.getByText("Image", { selector: "label" }),
    ).toBeInTheDocument();
    expect(within(group).getByText("Upload")).toBeInTheDocument();
    expect(
      screen.getByText("JPEG, PNG or WebP, up to 5 MB."),
    ).toBeInTheDocument();
    expect(fileInput()).toHaveAttribute(
      "accept",
      "image/jpeg,image/png,image/webp",
    );
    expect(thumb()).toBeNull();
  });

  it("opens the file dialog from the keyboard, with Enter and with Space", async () => {
    await open();
    const click = vi.spyOn(HTMLInputElement.prototype, "click");

    expect(card()).toHaveAttribute("tabindex", "0");
    fireEvent.keyDown(card(), { key: "Enter" });
    expect(click).toHaveBeenCalledTimes(1);
    expect(click.mock.instances[0]).toBe(fileInput());
    const space = fireEvent.keyDown(card(), { key: " " });
    expect(click).toHaveBeenCalledTimes(2);
    // Space must not also scroll the page.
    expect(space).toBe(false);
    click.mockRestore();
  });

  it("uploads the file as a multipart `file` part with the CSRF token, and shows the image", async () => {
    await open();
    choose(png());

    await screen.findByRole("img", { name: "Product image" });
    expect(sent(api)).toHaveLength(1);
    const call = sent(api)[0]!;
    expect(call.body).toBeInstanceOf(FormData);
    const part = (call.body as FormData).get("file") as File;
    expect(part.name).toBe("photo.png");
    expect(part.size).toBe(4);
    expect(call.headers.get("X-CSRF-Token")).toBe("test-csrf-token");
    // The browser writes the multipart Content-Type with its boundary.
    expect(call.headers.has("Content-Type")).toBe(false);
    const [id] = [...api.state.uploads.keys()];
    expect(thumb()).toHaveAttribute("src", `/api/v1/uploads/${id}/content`);
    expect(thumb()).toHaveStyle({ objectFit: "cover" });
    expect(screen.queryByRole("button", { name: "Upload" })).toBeNull();
    // Focus went to what replaced the card.
    expect(replaceButton()).toHaveFocus();
    expect(removeButton()).toBeInTheDocument();
  });

  it("sends the upload's id when the product is created", async () => {
    await open();
    await fillValid();
    choose(png());
    await screen.findByRole("img", { name: "Product image" });
    const [id] = [...api.state.uploads.keys()];

    fireEvent.click(screen.getByRole("button", { name: "Create product" }));
    await screen.findByText("Product created.");

    const body = api.called(create)[0]!.body as Record<string, unknown>;
    expect(body["image_upload_id"]).toBe(id);
    expect(api.state.products.at(-1)!.image).toEqual({
      id,
      url: `/api/v1/uploads/${id}/content`,
    });
    expect(window.confirm).not.toHaveBeenCalled();
  });

  it("sends no image when none was chosen, or when it was removed", async () => {
    await open();
    await fillValid();
    choose(png());
    await screen.findByRole("img", { name: "Product image" });
    fireEvent.click(removeButton());

    // The card is back, with focus.
    await waitFor(() => expect(card()).toHaveFocus());
    await removed();
    fireEvent.click(screen.getByRole("button", { name: "Create product" }));
    await screen.findByText("Product created.");

    const body = api.called(create)[0]!.body as Record<string, unknown>;
    expect("image_upload_id" in body).toBe(false);
  });

  it("refuses a file of another type before sending anything", async () => {
    await open();
    choose(new File(["GIF89a"], "anim.gif", { type: "image/gif" }));

    expect(await screen.findByText(imageMessages.type)).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent(imageMessages.type);
    expect(sent(api)).toHaveLength(0);
    expect(thumb()).toBeNull();
    // Still the card: another file can be chosen.
    expect(card()).toBeInTheDocument();
  });

  it("refuses a file over 5 MB before sending anything, and takes exactly 5 MB", async () => {
    await open();
    const five = 5 * 1024 * 1024;
    choose(
      new File([new Uint8Array(five + 1)], "big.png", { type: "image/png" }),
    );

    expect(await screen.findByText(imageMessages.size)).toBeInTheDocument();
    expect(sent(api)).toHaveLength(0);

    choose(
      new File([new Uint8Array(five)], "limit.png", { type: "image/png" }),
    );
    await screen.findByRole("img", { name: "Product image" });
    expect(sent(api)).toHaveLength(1);
    // The refusal is gone with the next upload.
    expect(screen.queryByText(imageMessages.size)).toBeNull();
  });

  it.each([
    ["is too large", imageMessages.size],
    ["must be a JPEG, PNG or WebP image", imageMessages.type],
    ["is required", imageMessages.failed],
  ])("shows the API's 422 %s under the field", async (apiMessage, shown) => {
    api.on(uploads, () =>
      apiError(422, "Validation failed", { file: [apiMessage] }),
    );
    await open();
    choose(png());

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent(shown);
    expect(thumb()).toBeNull();
    expect(card()).toBeInTheDocument();
  });

  it("says so inline when the network fails, and Retry sends the same file again", async () => {
    api.on(uploads, () => {
      throw new TypeError("Failed to fetch");
    });
    await open();
    choose(png());

    expect(
      await screen.findByText(
        "Cannot reach the server. Check your connection.",
      ),
    ).toBeInTheDocument();
    api.off(uploads);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));

    await screen.findByRole("img", { name: "Product image" });
    expect(sent(api)).toHaveLength(2);
    const files = sent(api).map(
      (call) => (call.body as FormData).get("file") as File,
    );
    expect(files[1]!.name).toBe(files[0]!.name);
    expect(screen.queryByText(/Cannot reach/)).toBeNull();
  });

  it("shows Uploading… on the card and keeps Create product off until the file is stored", async () => {
    const release = api.hold(uploads);
    await open();
    await fillValid();
    choose(png());

    expect(
      await screen.findByText(imageMessages.uploading),
    ).toBeInTheDocument();
    const create = screen.getByRole("button", {
      name: /^Create product/,
    });
    expect(create).toBeDisabled();
    expect(create).toHaveTextContent("Wait for the image to finish uploading");
    // Submitting by another way sends nothing either.
    fireEvent.submit(create.closest("form")!);
    expect(api.called("POST /api/v1/products")).toHaveLength(0);

    release();
    await screen.findByRole("img", { name: "Product image" });
    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Create product" }),
      ).toBeEnabled(),
    );
    expect(
      screen.queryByText("Wait for the image to finish uploading"),
    ).toBeNull();
  });

  it("ends at the login page when the upload answers 401, without a leave prompt", async () => {
    await open();
    type(box("Name"), "Typed before the session ended");
    // A "no" to a prompt would drop the navigation to the login page.
    vi.mocked(window.confirm).mockReturnValue(false);
    api.on(uploads, () => apiError(401, "authentication required"));
    choose(png());

    await screen.findByRole("button", { name: "Sign in" });
    expect(window.confirm).not.toHaveBeenCalled();
    expect(location()).toMatch(
      /^\/login\?reason=expired&to=%2Fb%2FBKK%2Fproducts%2Fnew/,
    );
  });

  it("returns focus to the card after an upload the API refused", async () => {
    api.on(uploads, () =>
      apiError(422, "Validation failed", { file: ["is too large"] }),
    );
    await open();
    choose(png());

    await screen.findByRole("alert");
    await waitFor(() => expect(card()).toHaveFocus());
  });

  it("returns focus to the card after a network failure, and Retry is a touch-size button of its own line", async () => {
    api.on(uploads, () => {
      throw new TypeError("Failed to fetch");
    });
    await open();
    choose(png());

    const retry = await screen.findByRole("button", { name: "Retry" });
    await waitFor(() => expect(card()).toHaveFocus());
    expect(retry).toHaveClass("backroom-touch");
    expect(retry).not.toHaveClass("ant-btn-sm");
    // Not on the line of the message.
    expect(retry.parentElement).not.toBe(
      screen.getByRole("alert").parentElement,
    );
  });

  it("returns focus to the card after a file the browser check refused", async () => {
    await open();
    choose(new File(["GIF89a"], "anim.gif", { type: "image/gif" }));

    await screen.findByText(imageMessages.type);
    expect(card()).toHaveFocus();
  });

  it("does not move focus when the upload answers 401", async () => {
    api.on(uploads, () => apiError(401, "authentication required"));
    await open();
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    choose(png());

    await screen.findByRole("button", { name: "Sign in" });
    expect(
      focus.mock.instances.filter(
        (el) =>
          (el as HTMLElement).getAttribute("role") === "button" &&
          (el as HTMLElement).closest(".ant-upload-select"),
      ),
    ).toHaveLength(0);
    focus.mockRestore();
  });

  it("cancels an upload on its way: nothing is sent on, the card is back and Create product is on again", async () => {
    const release = api.hold(uploads);
    await open();
    await fillValid();
    choose(png());

    await screen.findByText(imageMessages.uploading);
    expect(
      screen.getByRole("button", { name: /^Create product/ }),
    ).toBeDisabled();
    fireEvent.click(
      within(screen.getByRole("group", { name: "Image" })).getByRole("button", {
        name: "Cancel",
      }),
    );

    await waitFor(() =>
      expect(
        screen.getByRole("button", { name: "Create product" }),
      ).toBeEnabled(),
    );
    expect(screen.queryByText(imageMessages.uploading)).toBeNull();
    expect(thumb()).toBeNull();
    expect(card()).toHaveFocus();
    release();
    // What the held request does after it is let go changes nothing.
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(thumb()).toBeNull();
    expect(api.called("POST /api/v1/products")).toHaveLength(0);
  });

  it("shows the API's refusal of the image when the product is created", async () => {
    await open();
    await fillValid();
    choose(png());
    await screen.findByRole("img", { name: "Product image" });
    api.on("POST /api/v1/products", () =>
      apiError(422, "Validation failed", {
        image_upload_id: ["does not exist"],
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Create product" }));

    const group = screen.getByRole("group", { name: "Image" });
    expect(
      await within(group.closest(".ant-form-item") as HTMLElement).findByText(
        "The image does not exist.",
      ),
    ).toBeInTheDocument();
  });
});

describe("the image field on a saved product", () => {
  let api: Api;
  const box = (name: string) => screen.getByRole("textbox", { name });
  const key = `PATCH /api/v1/products/${oxford}`;

  async function open() {
    renderAt(`/products/${oxford}/edit`);
    await screen.findByRole("heading", { name: "Oxford Shirt" });
    await waitFor(() => expect(box("Name")).toHaveValue("Oxford Shirt"));
  }

  const status = () =>
    screen.getByText(
      /^(All changes saved|Saving…|Unsaved changes|Uploading image…|Could not save)/,
    );

  beforeEach(() => {
    resetSession();
    api = installFakeApi({ signedIn: true });
    window.confirm = vi.fn(() => true);
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  it("shows the saved image with a way to remove it, and no card", async () => {
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    await open();

    expect(thumb()).toHaveAttribute("src", image.url);
    expect(removeButton()).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Upload" })).toBeNull();
    expect(status()).toHaveTextContent("All changes saved");
  });

  it("saves a removed image by itself as null, and nothing else", async () => {
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    await open();

    fireEvent.click(removeButton());
    expect(patches(api, oxford)).toHaveLength(0);
    await removed();
    await waitFor(() => expect(card()).toHaveFocus());
    await waitFor(() =>
      expect(status()).toHaveTextContent("All changes saved"),
    );
    expect(patches(api, oxford)).toHaveLength(1);
    expect(patchBody(api, oxford)).toEqual({
      version: 1,
      image_upload_id: null,
    });
    expect(
      api.state.products.find((row) => row.id === oxford)!.image,
    ).toBeNull();
  });

  it("saves a new image by itself, and nothing else", async () => {
    await open();

    choose(png());
    await screen.findByRole("img", { name: "Product image" });
    expect(patches(api, oxford)).toHaveLength(0);
    await advance(autoSaveDelayMs + 100);

    await waitFor(() =>
      expect(status()).toHaveTextContent("All changes saved"),
    );
    const [id] = [...api.state.uploads.keys()];
    expect(patchBody(api, oxford)).toEqual({ version: 1, image_upload_id: id });
  });

  it("does not send the image again with a later change to another field", async () => {
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    await open();

    type(box("Name"), "Renamed");
    await advance(autoSaveDelayMs + 100);

    await waitFor(() =>
      expect(status()).toHaveTextContent("All changes saved"),
    );
    expect(patchBody(api, oxford)).toEqual({ version: 1, name: "Renamed" });
  });

  it("waits for the upload before it saves, and says so", async () => {
    const release = api.hold(uploads);
    await open();

    type(box("Name"), "Renamed");
    choose(png());
    expect(
      await screen.findByText(imageMessages.uploading),
    ).toBeInTheDocument();
    expect(status()).toHaveTextContent("Uploading image…");
    const saveNow = screen.getByRole("button", { name: /^Save now/ });
    expect(saveNow).toBeDisabled();
    expect(saveNow).toHaveTextContent("Wait for the image to finish uploading");
    await advance(autoSaveDelayMs * 3);
    expect(patches(api, oxford)).toHaveLength(0);

    release();
    await screen.findByRole("img", { name: "Product image" });
    await advance(autoSaveDelayMs + 100);

    await waitFor(() =>
      expect(status()).toHaveTextContent("All changes saved"),
    );
    expect(patches(api, oxford)).toHaveLength(1);
    const [id] = [...api.state.uploads.keys()];
    expect(patchBody(api, oxford)).toEqual({
      version: 1,
      name: "Renamed",
      image_upload_id: id,
    });
  });

  it("puts the saved image back when the API does not accept the new one", async () => {
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    await open();
    api.on(key, () =>
      apiError(422, "Validation failed", {
        image_upload_id: ["does not exist"],
      }),
    );

    // Replaced at once, before the removal could be saved by itself.
    fireEvent.click(removeButton());
    choose(png());
    await advance(autoSaveDelayMs + 100);

    expect(
      await screen.findByText(/The image does not exist\./),
    ).toBeInTheDocument();
    await waitFor(() =>
      expect(
        screen.getAllByRole("img", { name: "Product image" }),
      ).toHaveLength(1),
    );
    expect(thumb()).toHaveAttribute("src", image.url);
    const [fresh] = [...api.state.uploads.keys()].filter(
      (id) => id !== image.id,
    );
    expect(patchBody(api, oxford)).toEqual({
      version: 1,
      image_upload_id: fresh,
    });
  });

  describe("replacing the image", () => {
    const withImage = async () => {
      const image = holdUpload(api);
      api.state.products.find((row) => row.id === oxford)!.image = image;
      await open();
      return image;
    };
    const fresh = (old: string) =>
      [...api.state.uploads.keys()].filter((id) => id !== old);

    it("opens the file dialog from Replace image", async () => {
      await withImage();
      const click = vi.spyOn(HTMLInputElement.prototype, "click");

      fireEvent.click(replaceButton());

      expect(click).toHaveBeenCalledTimes(1);
      expect(click.mock.instances[0]).toBe(fileInput());
      click.mockRestore();
    });

    it("keeps the old image, dimmed, under Uploading… and saves once with the new id, never null", async () => {
      const image = await withImage();
      const release = api.hold(uploads);

      choose(png());

      await screen.findByText(imageMessages.uploading);
      expect(thumb()).toHaveAttribute("src", image.url);
      expect(thumb()).toHaveStyle({ opacity: "0.45" });
      expect(replaceButton()).toBeDisabled();
      expect(removeButton()).toBeDisabled();
      await advance(autoSaveDelayMs * 3);
      expect(patches(api, oxford)).toHaveLength(0);

      release();
      await waitFor(() =>
        expect(thumb()).not.toHaveAttribute("src", image.url),
      );
      await waitFor(() => expect(replaceButton()).toHaveFocus());
      expect(thumb()).toHaveStyle({ opacity: "1" });
      await advance(autoSaveDelayMs + 100);
      await waitFor(() =>
        expect(status()).toHaveTextContent("All changes saved"),
      );
      expect(patches(api, oxford)).toHaveLength(1);
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        image_upload_id: fresh(image.id)[0],
      });
    });

    it.each([
      [
        "a file the browser check refuses",
        () => {
          choose(new File(["GIF89a"], "anim.gif", { type: "image/gif" }));
        },
        imageMessages.type,
      ],
      [
        "a 422 from the API",
        () => {
          api.on(uploads, () =>
            apiError(422, "Validation failed", { file: ["is too large"] }),
          );
          choose(png());
        },
        imageMessages.size,
      ],
      [
        "a network failure",
        () => {
          api.on(uploads, () => {
            throw new TypeError("Failed to fetch");
          });
          choose(png());
        },
        "Cannot reach the server. Check your connection.",
      ],
    ])(
      "leaves the old image and its value alone after %s",
      async (_name, act, shown) => {
        const image = await withImage();

        act();

        expect(await screen.findByText(shown)).toBeInTheDocument();
        expect(thumb()).toHaveAttribute("src", image.url);
        expect(thumb()).toHaveStyle({ opacity: "1" });
        await waitFor(() => expect(replaceButton()).toHaveFocus());
        await advance(autoSaveDelayMs * 2);
        expect(patches(api, oxford)).toHaveLength(0);
        expect(status()).toHaveTextContent("All changes saved");
      },
    );

    it("completes the replacement when Retry follows a network failure", async () => {
      const image = await withImage();
      api.on(uploads, () => {
        throw new TypeError("Failed to fetch");
      });
      choose(png());
      await screen.findByText(
        "Cannot reach the server. Check your connection.",
      );
      api.off(uploads);

      fireEvent.click(screen.getByRole("button", { name: "Retry" }));

      await waitFor(() =>
        expect(thumb()).not.toHaveAttribute("src", image.url),
      );
      await advance(autoSaveDelayMs + 100);
      await waitFor(() =>
        expect(status()).toHaveTextContent("All changes saved"),
      );
      expect(patches(api, oxford)).toHaveLength(1);
      expect(patchBody(api, oxford)).toEqual({
        version: 1,
        image_upload_id: fresh(image.id)[0],
      });
    });

    it("cancels a replacement: the old image and value stay, nothing is saved, Save now is on again", async () => {
      const image = await withImage();
      const release = api.hold(uploads);
      type(box("Name"), "Renamed");
      choose(png());
      await screen.findByText(imageMessages.uploading);
      expect(screen.getByRole("button", { name: /^Save now/ })).toBeDisabled();

      fireEvent.click(
        within(screen.getByRole("group", { name: "Image" })).getByRole(
          "button",
          {
            name: "Cancel",
          },
        ),
      );

      await waitFor(() =>
        expect(screen.getByRole("button", { name: "Save now" })).toBeEnabled(),
      );
      expect(thumb()).toHaveAttribute("src", image.url);
      expect(thumb()).toHaveStyle({ opacity: "1" });
      await waitFor(() => expect(replaceButton()).toHaveFocus());
      release();
      await advance(autoSaveDelayMs + 100);
      await waitFor(() =>
        expect(status()).toHaveTextContent("All changes saved"),
      );
      // Only the rename: the cancelled image was never the value.
      expect(patchBody(api, oxford)).toEqual({ version: 1, name: "Renamed" });
    });

    it("shows Image not available when the file cannot be loaded, and keeps Replace and Remove", async () => {
      await withImage();

      fireEvent.error(thumb()!);

      expect(
        await screen.findByText(imageMessages.missing),
      ).toBeInTheDocument();
      expect(thumb()).toBeNull();
      expect(replaceButton()).toBeEnabled();
      expect(removeButton()).toBeEnabled();
    });
  });

  it("ends at the login page when the upload answers 401, without a leave prompt", async () => {
    await open();
    type(box("Name"), "Typed before the session ended");
    vi.mocked(window.confirm).mockReturnValue(false);
    api.on(uploads, () => apiError(401, "authentication required"));
    choose(png());

    await screen.findByRole("button", { name: "Sign in" });
    expect(window.confirm).not.toHaveBeenCalled();
    expect(location()).toMatch(/^\/login\?reason=expired&to=/);
  });
});

describe("the thumbnail in the products list", () => {
  beforeEach(() => {
    resetSession();
    window.confirm = vi.fn(() => true);
  });

  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    cleanup();
  });

  it("gives the images the 40 by 40 class, lazy loading and no name, and a block for a product without one", async () => {
    const api = installFakeApi({ signedIn: true });
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    renderAt("/products");
    await screen.findByText("Oxford Shirt");

    const row = screen.getByText("Oxford Shirt").closest("tr") as HTMLElement;
    const img = row.querySelector("img")!;
    expect(img).toHaveAttribute("src", image.url);
    expect(img).toHaveAttribute("alt", "");
    expect(img).toHaveAttribute("loading", "lazy");
    expect(img).toHaveClass("backroom-thumb");
    // A product without an image gets the block, and no image.
    const other = screen
      .getByText("Basic T-Shirt")
      .closest("tr") as HTMLElement;
    expect(other.querySelector("img")).toBeNull();
    expect(other.querySelector(".backroom-thumb-empty")).not.toBeNull();
    // No request for an upload besides the image itself (jsdom loads none).
    expect(
      api.calls.filter((call) => call.path.startsWith("/api/v1/uploads")),
    ).toHaveLength(0);
  });
  it("shows the block of a product without an image when the image file cannot be loaded", async () => {
    const api = installFakeApi({ signedIn: true });
    const image = holdUpload(api);
    api.state.products.find((row) => row.id === oxford)!.image = image;
    renderAt("/products");
    await screen.findByText("Oxford Shirt");
    const row = screen.getByText("Oxford Shirt").closest("tr") as HTMLElement;

    fireEvent.error(row.querySelector("img")!);

    await waitFor(() => expect(row.querySelector("img")).toBeNull());
    expect(row.querySelector(".backroom-thumb-empty")).not.toBeNull();
  });
});
