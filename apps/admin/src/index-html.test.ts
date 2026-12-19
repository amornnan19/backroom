import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

describe("index.html", () => {
  // The emailed links carry a token in the query. Only the origin may leave
  // with a request, so the token cannot travel in a Referer header.
  it("sends only the origin as the referrer", () => {
    // Vitest runs from apps/admin.
    const html = readFileSync(resolve(process.cwd(), "index.html"), "utf8");
    expect(html).toContain('<meta name="referrer" content="strict-origin" />');
  });
});
