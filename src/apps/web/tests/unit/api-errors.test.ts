import { afterAll, afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";

import { http } from "../../src/spx/api/client";
import { me } from "../../src/spx/api/iam/auth";
import { listInputPage } from "../../src/spx/api/ingest/inputs";
import { previewParsingRule } from "../../src/spx/api/ingest/parsing-rules";
import { useIdentity } from "../../src/spx/iam/session";
import { createServer } from "node:http";

const id = "bfdb6dba-d146-43a0-a9e1-251e0c955442";
let status = 401;
let body: Record<string, unknown> | undefined;
const server = createServer((_request, response) => {
  response.writeHead(status, { "Content-Type": body ? "application/json" : "text/plain", "X-Request-ID": id });
  response.end(body ? JSON.stringify(body) : "secret-upstream-error");
});
beforeAll(async () => {
  await new Promise<void>((resolve) => server.listen(0, "127.0.0.1", resolve));
  const address = server.address();
  if (!address || typeof address === "string") throw Error("Missing owned listener");
  http.defaults.baseURL = `http://127.0.0.1:${address.port}`;
});
beforeEach(() => {
  body = undefined;
  vi.spyOn(console, "error").mockImplementation(() => undefined);
  useIdentity.setState({ status: "authenticated" });
});
afterEach(() => vi.restoreAllMocks());
afterAll(async () => {
  server.closeAllConnections();
  await new Promise<void>((resolve, reject) => server.close((error) => (error ? reject(error) : resolve())));
});
it("expires identity on a non-JSON 401 and keeps the safe request ID", async () => {
  status = 401;
  await expect(me()).rejects.toMatchObject({ status: 401, code: "unauthenticated", requestID: id });
  expect(useIdentity.getState().status).toBe("anonymous");
  expect(JSON.stringify(vi.mocked(console.error).mock.calls)).not.toContain("secret-");
});
it("marks a malformed 503 unavailable without logging its body", async () => {
  status = 503;
  await expect(me()).rejects.toMatchObject({ status: 503, code: "service_unavailable" });
  expect(useIdentity.getState().status).toBe("unavailable");
  expect(JSON.stringify(vi.mocked(console.error).mock.calls)).not.toContain("secret-");
});

it("preserves the authenticated shell when a business collection is unavailable", async () => {
  status = 503;
  await expect(listInputPage({ limit: 20 })).rejects.toMatchObject({ status: 503, code: "service_unavailable" });
  expect(useIdentity.getState().status).toBe("authenticated");
});

it("preserves actionable rule validation errors and the request ID", async () => {
  status = 400;
  const fields = [{ field: "name", code: "invalid_type" }];
  body = { code: "invalid_request", message: "Invalid request", data: null, request_id: id, field_errors: fields };
  await expect(
    previewParsingRule(
      {
        phase: "events",
        name: "",
        vendor_name: "",
        product_name: "",
        samples: ["sample"],
        definition: {
          parser: { type: "vrl", source: ". = {}" },
          match_conditions: null,
          additional_fields: [],
          event_contract_version: "v1",
          output_mappings: [],
        },
      },
      new AbortController().signal,
    ),
  ).rejects.toMatchObject({
    status,
    code: "invalid_request",
    fieldErrors: fields,
    requestID: id,
  });
});

it.each([
  [500, "internal_error"],
  [503, "service_unavailable"],
] as const)("keeps collection failures (%i) separate from form errors", async (responseStatus, code) => {
  status = responseStatus;
  body = { code, message: "Unavailable", data: null, request_id: id };
  await expect(listInputPage({ limit: 20 })).rejects.toMatchObject({ status, code, fieldErrors: [], requestID: id });
  expect(useIdentity.getState().status).toBe("authenticated");
});
