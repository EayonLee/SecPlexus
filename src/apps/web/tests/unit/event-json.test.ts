import { describe, expect, it } from "vitest";

import { formatEventJson, formatJsonBody, parseEventResponse } from "@/spx/api/ingest/event-json";

describe("event JSON evidence", () => {
  it("retains unsafe event integers and keeps catalog IDs numeric", () => {
    const body = '{"class_uid":4002,"meta":{"value":9007199254740993}}';
    const decoded = parseEventResponse(body);
    expect(decoded).toMatchObject({ class_uid: 4002 });
    expect(formatEventJson(decoded)).toBe(body);
  });

  it("renders a JSON Pointer body with exact numbers, including literal null", () => {
    const body = '{"a/b":{"~value":[9007199254740993,2.370,null]}}';
    expect(formatJsonBody(body, "/a~1b/~0value")).toBe("[\n  9007199254740993,\n  2.370,\n  null\n]");
    expect(formatJsonBody(body, "/a~1b/~0value/2")).toBe("null");
    expect(formatJsonBody(body, "/a~1b/~0value/0/value")).toBeUndefined();
  });
});
