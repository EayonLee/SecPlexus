import { isLosslessNumber, isSafeNumber, LosslessNumber, parse, stringify } from "lossless-json";

/** Keep exact event numbers while still returning ordinary numbers for envelope and catalog IDs. */
export function parseEventResponse(data: unknown) {
  if (typeof data !== "string" || !data.trim()) return data;
  try {
    return parse(data, undefined, (value) =>
      isSafeNumber(value) ? Number(value) : new LosslessNumber(value),
    );
  } catch (error) {
    // The platform HTTP client also handles empty and non-JSON proxy failures.
    if (error instanceof SyntaxError) return data;
    throw error;
  }
}

/** Render the actual JSON value, including decimal and integer text stored by the decoder. */
export function formatEventJson(data: unknown, pretty = false) {
  return stringify(data, undefined, pretty ? 2 : undefined);
}

/** Look up a body in the retained JSON without coercing source-side numbers. */
export function formatJsonBody(source: string, pointer: string | null | undefined) {
  if (pointer == null) return;
  let value: unknown;
  try {
    value = parse(source, undefined, { onDuplicateKey: ({ newValue }) => newValue });
  } catch {
    return;
  }
  for (const segment of pointer ? pointer.slice(1).split("/") : []) {
    const key = segment.replaceAll("~1", "/").replaceAll("~0", "~");
    if (!value || typeof value !== "object" || isLosslessNumber(value) || !Object.hasOwn(value, key)) return;
    value = Reflect.get(value, key);
  }
  return typeof value === "string" ? value : formatEventJson(value, true);
}
