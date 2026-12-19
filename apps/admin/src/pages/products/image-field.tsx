import { useOnError } from "@refinedev/core";
import { Button, Typography, Upload, type UploadFile } from "antd";
import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { useAccess } from "../../access";
import type { ProductImage, UploadResponse } from "../../api";
import {
  failureMessage,
  isRequestError,
  rawFieldMessage,
} from "../../api/errors";
import { upload, type RequestError } from "../../api/http";
import { Icon, deletePath, plusPath, tagPath, uploadPath } from "../../icons";

// The image of a product. A control of the product form: Ant Design's `Form.Item`
// hands it `value` and `onChange`, so a change of the image goes through the
// form like any other field.

const uploadsPath = "/api/v1/uploads";
const maxBytes = 5 * 1024 * 1024;
const accepted = ["image/jpeg", "image/png", "image/webp"];

export const imageMessages = {
  hint: "JPEG, PNG or WebP, up to 5 MB.",
  type: "Choose a JPEG, PNG or WebP image.",
  size: "The image must be 5 MB or smaller.",
  failed: "The image could not be uploaded.",
  uploading: "Uploading…",
  missing: "Image not available",
};

// The API's own words for the two refusals the screen has sentences for.
const apiTooLarge = "is too large";
const apiWrongType = "must be a JPEG, PNG or WebP image";

type Props = {
  value?: ProductImage | undefined;
  onChange?: (image: ProductImage | undefined) => void;
  // What the API said about the field when the product was saved.
  message?: string | undefined;
  // Called with true while a file is on its way, and false when it is not.
  onBusyChange: (busy: boolean) => void;
  // Called when the upload was answered 401, before Refine is told: the page
  // drops its leave guard first, so the sign-out is not swallowed by a prompt.
  onSessionEnded: () => void;
};

// What to say about a refused file before it is sent.
export function refusalOf(file: { type: string; size: number }) {
  if (!accepted.includes(file.type)) {
    return imageMessages.type;
  }
  return file.size > maxBytes ? imageMessages.size : undefined;
}

function problemOf(failure: RequestError): string {
  if (failure.statusCode === 422) {
    switch (rawFieldMessage(failure, "file")) {
      case apiTooLarge:
        return imageMessages.size;
      case apiWrongType:
        return imageMessages.type;
    }
    return imageMessages.failed;
  }
  return failureMessage(failure, imageMessages.failed);
}

export function ImageField({
  value,
  onChange,
  message,
  onBusyChange,
  onSessionEnded,
}: Props) {
  const { mutate: checkError } = useOnError();
  // Uploading and replacing need `uploads:create`; without it the image is
  // only shown.
  const canUpload = useAccess().can("uploads", "create");
  const [uploading, setUploading] = useState(false);
  const [problem, setProblem] = useState<string>();
  // The file a request could not send because the network failed.
  const [retryFile, setRetryFile] = useState<Blob>();
  // The address of the image whose file could not be loaded.
  const [missingUrl, setMissingUrl] = useState<string>();
  // Where focus goes once the control the user acted on is back in place: the
  // card when there is no image, `Replace image` when there is one.
  const focusNext = useRef<"card" | "replace">(undefined);
  // Counts the requests for focus, so the effect below runs for each one even
  // when the render it follows changed nothing else (an upload that failed at
  // once leaves `uploading` as it was).
  const [focusRequests, setFocusRequests] = useState(0);
  const wrapper = useRef<HTMLDivElement>(null);
  const replaceButton = useRef<HTMLButtonElement>(null);
  const request = useRef<AbortController>(undefined);
  const current = useRef(value);
  useEffect(() => {
    current.current = value;
  }, [value]);

  useEffect(() => () => request.current?.abort(), []);

  function focusAfterRender(target: "card" | "replace") {
    focusNext.current = target;
    setFocusRequests((n) => n + 1);
  }
  const starter = () => (current.current ? "replace" : "card");

  // Runs after the value or the upload state changed: the card or the image
  // the user acted on has been replaced by the one that takes focus.
  useEffect(() => {
    if (uploading) {
      return;
    }
    if (focusNext.current === "card" && !value) {
      wrapper.current
        ?.querySelector<HTMLElement>(".ant-upload-select [role=button]")
        ?.focus();
      focusNext.current = undefined;
    } else if (focusNext.current === "replace" && value) {
      replaceButton.current?.focus();
      focusNext.current = undefined;
    }
  }, [value, uploading, focusRequests]);

  async function send(file: Blob) {
    request.current?.abort();
    const own = new AbortController();
    request.current = own;
    setProblem(undefined);
    setRetryFile(undefined);
    setUploading(true);
    onBusyChange(true);
    try {
      const response = await upload<UploadResponse>(
        uploadsPath,
        file,
        own.signal,
      );
      if (own.signal.aborted) {
        return;
      }
      focusAfterRender("replace");
      onChange?.({ id: response.data.id, url: response.data.url });
    } catch (error) {
      if (own.signal.aborted) {
        return;
      }
      const failure: RequestError = isRequestError(error)
        ? error
        : { statusCode: 0, message: "Network error" };
      if (failure.statusCode === 401) {
        // The session ends: the page lets go of its guard, then Refine signs
        // the user out.
        onSessionEnded();
        checkError(failure);
        return;
      }
      focusAfterRender(starter());
      setProblem(problemOf(failure));
      if (failure.statusCode === 0 || failure.fromApi === false) {
        setRetryFile(file);
      }
    } finally {
      // A request that was cancelled, or replaced by a newer one, has already
      // put the state where it belongs.
      if (request.current === own) {
        setUploading(false);
        onBusyChange(false);
      }
    }
  }

  // Stops the upload on its way: the value is not touched, the busy state ends
  // and focus goes back to the control that started it.
  function cancel() {
    request.current?.abort();
    request.current = undefined;
    focusAfterRender(starter());
    setProblem(undefined);
    setRetryFile(undefined);
    setUploading(false);
    onBusyChange(false);
  }

  function remove() {
    focusAfterRender("card");
    onChange?.(undefined);
    setProblem(undefined);
    setRetryFile(undefined);
  }

  // rc-upload opens the file dialog on Enter only; a button answers Space too.
  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const target = event.target as HTMLElement;
    if (
      event.key === " " &&
      target.getAttribute("role") === "button" &&
      target.closest(".ant-upload-select")
    ) {
      event.preventDefault();
      wrapper.current
        ?.querySelector<HTMLInputElement>("input[type=file]")
        ?.click();
    }
  }

  // The old image stays in the list while its replacement is on its way: the
  // value changes only when the upload has succeeded.
  const files: UploadFile[] =
    value || uploading
      ? [
          {
            // One fixed uid: the field shows a single tile, and a uid that
            // changed with the image made the list animate the old tile out
            // beside the new one (two tiles for half a second).
            uid: "product-image",
            name: "Product image",
            status: uploading ? "uploading" : "done",
            ...(value ? { url: value.url } : {}),
          },
        ]
      : [];
  const missing = value !== undefined && missingUrl === value.url;
  const shown = problem ?? message;

  if (!canUpload) {
    return (
      <div role="group" aria-label="Image" className="backroom-image-field">
        {value ? (
          <div className="backroom-image-row">
            <div className="backroom-image-tile">
              {missing ? (
                <div className="backroom-image-missing">
                  <Icon path={tagPath} outline />
                  <div>{imageMessages.missing}</div>
                </div>
              ) : (
                <img
                  src={value.url}
                  alt="Product image"
                  style={{ objectFit: "cover" }}
                  onError={() => setMissingUrl(value.url)}
                />
              )}
            </div>
          </div>
        ) : (
          <Typography.Text type="secondary">No image</Typography.Text>
        )}
        {message ? (
          <Typography.Text type="danger" role="alert">
            {message}
          </Typography.Text>
        ) : null}
      </div>
    );
  }

  return (
    <div
      ref={wrapper}
      role="group"
      aria-label="Image"
      className="backroom-image-field"
      onKeyDown={onKeyDown}
    >
      <Upload
        listType="picture-card"
        maxCount={1}
        // Without this the card is not a button and Tab does not reach it.
        hasControlInside={false}
        accept={accepted.join(",")}
        fileList={files}
        // One image: the card to upload to is out of the way while there is
        // one, or one is on its way, and comes back when it is removed. It is
        // hidden, not left out: rc-upload aborts what is in flight when its
        // trigger unmounts.
        style={files.length > 0 ? { display: "none" } : {}}
        showUploadList={{ showPreviewIcon: false, showRemoveIcon: true }}
        beforeUpload={(file) => {
          const refusal = refusalOf(file);
          if (refusal) {
            // Nothing is sent, and the file does not enter the list.
            setProblem(refusal);
            setRetryFile(undefined);
            // Nothing the focus was on has moved: it goes back at once.
            if (starter() === "replace") {
              replaceButton.current?.focus();
            } else {
              wrapper.current
                ?.querySelector<HTMLElement>(".ant-upload-select [role=button]")
                ?.focus();
            }
            return Upload.LIST_IGNORE;
          }
          return true;
        }}
        // rc-upload (AjaxUploader.processFile) calls this with
        // `{ action, filename, data, file, headers, withCredentials, method,
        // onProgress, onSuccess, onError }`: `file` is the RcFile that passed
        // `beforeUpload` (a `File` with a `uid`). It keeps what is returned and
        // calls its `abort()` when the field unmounts.
        customRequest={({ file }) => {
          if (typeof file !== "string") {
            void send(file);
          }
          return { abort: () => request.current?.abort() };
        }}
        itemRender={() => (
          <div className="backroom-image-row">
            <div className="backroom-image-tile">
              {value ? (
                missing ? (
                  <div className="backroom-image-missing">
                    <Icon path={tagPath} outline />
                    <div>{imageMessages.missing}</div>
                  </div>
                ) : (
                  <img
                    src={value.url}
                    alt="Product image"
                    style={{
                      objectFit: "cover",
                      opacity: uploading ? 0.45 : 1,
                    }}
                    onError={() => setMissingUrl(value.url)}
                  />
                )
              ) : null}
              {uploading ? (
                <div className="backroom-image-uploading">
                  <span aria-live="polite">{imageMessages.uploading}</span>
                  <Button type="link" size="small" onClick={cancel}>
                    Cancel
                  </Button>
                </div>
              ) : null}
            </div>
            {value ? (
              <div className="backroom-image-actions">
                <Button
                  ref={replaceButton}
                  className="backroom-image-action"
                  aria-label="Replace image"
                  disabled={uploading}
                  icon={<Icon path={uploadPath} outline />}
                  onClick={() =>
                    wrapper.current
                      ?.querySelector<HTMLInputElement>("input[type=file]")
                      ?.click()
                  }
                />
                <Button
                  className="backroom-image-action"
                  aria-label="Remove image"
                  disabled={uploading}
                  icon={<Icon path={deletePath} outline />}
                  onClick={remove}
                />
              </div>
            ) : null}
          </div>
        )}
      >
        <div className="backroom-image-card">
          <Icon path={plusPath} />
          <div>Upload</div>
        </div>
      </Upload>
      {shown ? (
        <div>
          <Typography.Text type="danger" role="alert">
            {shown}
          </Typography.Text>
          {retryFile ? (
            <div>
              <Button
                type="link"
                className="backroom-touch"
                onClick={() => void send(retryFile)}
              >
                Retry
              </Button>
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
