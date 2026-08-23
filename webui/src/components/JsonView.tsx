import { tokenizeJson, type JsonToken } from "@/lib/jsonTokens";
import { useMemo } from "react";
import { isSseStream, unwrapSSE, framesToString } from "@/lib/sse";

const COLOR_CLASS: Record<JsonToken["kind"], string> = {
  key: "jv-key",
  string: "jv-string",
  number: "jv-number",
  bool: "jv-bool",
  null: "jv-null",
  punc: "jv-punc",
};

// Visible cap for bodies that are very large (e.g. long streaming chunks).
// Past this we truncate and show a footer; parsing still works on the slice.
const MAX_BYTES = 256 * 1024;

// Accept anything: a string body, a JSON value (already parsed), or
// undefined/null. When the caller has an unknown value (e.g. a tool
// result that may be string OR parsed object), we normalize to a string
// here so callers don't have to handle both shapes (avoids double-stringify).
export function JsonView({
  body,
  className,
  placeholder,
}: {
  body?: string | null | unknown;
  className?: string;
  placeholder?: string;
}) {
  const { tokens, truncated, totalBytes, raw } = useMemo(() => {
    const raw = bodyToString(body);
    const totalBytes = raw.length;
    const slice = totalBytes > MAX_BYTES ? raw.slice(0, MAX_BYTES) : raw;
    const pretty = tryPretty(slice);
    const tokens = tokenizeJson(pretty);
    return { tokens, truncated: totalBytes > MAX_BYTES, totalBytes, raw };
  }, [body]);

  if (!raw) {
    return (
      <pre className={`text-[11px] text-neutral-400 italic ${className ?? ""}`}>
        {placeholder ?? "empty body"}
      </pre>
    );
  }

  return (
    <div className={className}>
      <pre className="text-[11px] leading-5 font-mono whitespace-pre-wrap break-words">
        {tokens.map((t, i) => (
          <span key={i} className={COLOR_CLASS[t.kind]}>
            {t.value}
          </span>
        ))}
        {truncated && (
          <span className="text-neutral-500 italic">
            {"\n"}… truncated {Math.round(totalBytes / 1024)}KB total
          </span>
        )}
      </pre>
    </div>
  );
}

// Coerce any shape into a plain string for the tokenizer. Strings pass
// through; objects/arrays/null/undefined/boolean/number are JSON-stringified
// or rendered as their literal so we never lose information or fall into
// the "empty body" placeholder for non-empty values.
function bodyToString(body: string | null | unknown): string {
  if (body == null) return "";
  if (typeof body === "string") return body;
  if (typeof body === "number" || typeof body === "boolean") return String(body);
  try {
    return JSON.stringify(body, null, 2);
  } catch {
    return String(body);
  }
}

// If the body is valid JSON, pretty-print it before tokenizing so the spans
// have natural line breaks. If not (streaming chunks, SSE, non-JSON), fall
// back to the raw string — the tokenizer still emits sensible spans.
function tryPretty(s: string): string {
  if (isSseStream(s)) {
    const { frames } = unwrapSSE(s);
    return framesToString(frames);
  }

  const trimmed = s.trim();
  if (!trimmed) return s;
  if (trimmed.startsWith("{") || trimmed.startsWith("[")) {
    try {
      return JSON.stringify(JSON.parse(trimmed), null, 2);
    } catch {
      return s;
    }
  }
  return s;
}
