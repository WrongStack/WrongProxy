// Tiny JSON tokenizer used by JsonView. Avoids pulling in a heavyweight
// highlighter for what amounts to six token classes. Returns a flat array
// of spans so React can render them as plain <span> nodes — fast for large
// bodies and friendly to streaming chunks that aren't always valid JSON.
//
// Token kinds: punc | key | string | number | bool | null

export type JsonToken =
  | { kind: "punc"; value: string }
  | { kind: "key"; value: string }
  | { kind: "string"; value: string }
  | { kind: "number"; value: string }
  | { kind: "bool"; value: string }
  | { kind: "null"; value: string };

export function tokenizeJson(input: string): JsonToken[] {
  const out: JsonToken[] = [];
  const n = input.length;
  let i = 0;

  const push = (t: JsonToken) => out.push(t);

  while (i < n) {
    const c = input[i];

    // Whitespace — passthrough text node via punc? no, skip.
    if (c === " " || c === "\n" || c === "\t" || c === "\r") {
      i++;
      continue;
    }

    // Object key: "..." followed by optional ws then ':'
    if (c === '"') {
      const { value, end, ok } = readString(input, i);
      if (!ok) {
        // Malformed — emit as raw char and advance.
        push({ kind: "string", value: input[i] });
        i++;
        continue;
      }
      // Look ahead for ':' (skipping whitespace) to decide if this is a key.
      let j = end + 1;
      while (j < n && (input[j] === " " || input[j] === "\t" || input[j] === "\n" || input[j] === "\r")) j++;
      if (input[j] === ":") {
        push({ kind: "key", value });
      } else {
        push({ kind: "string", value });
      }
      i = end + 1;
      continue;
    }

    if (c === "t" && input.startsWith("true", i)) {
      push({ kind: "bool", value: "true" });
      i += 4;
      continue;
    }
    if (c === "f" && input.startsWith("false", i)) {
      push({ kind: "bool", value: "false" });
      i += 5;
      continue;
    }
    if (c === "n" && input.startsWith("null", i)) {
      push({ kind: "null", value: "null" });
      i += 4;
      continue;
    }

    if (c === "-" || (c >= "0" && c <= "9")) {
      const { value, end } = readNumber(input, i);
      push({ kind: "number", value });
      i = end;
      continue;
    }

    // Punctuation: { } [ ] , :
    if ("{}[],:".includes(c)) {
      push({ kind: "punc", value: c });
      i++;
      continue;
    }

    // Anything else — emit single character as a string so we never lose data.
    push({ kind: "string", value: input[i] });
    i++;
  }

  return out;
}

function readString(input: string, start: number): { value: string; end: number; ok: boolean } {
  // start points at opening quote
  let i = start + 1;
  let buf = "";
  const n = input.length;
  while (i < n) {
    const c = input[i];
    if (c === "\\" && i + 1 < n) {
      buf += input[i] + input[i + 1];
      i += 2;
      continue;
    }
    if (c === '"') {
      return { value: `"${buf}"`, end: i, ok: true };
    }
    buf += c;
    i++;
    // Safety: give up on strings longer than 64KB
    if (buf.length > 1 << 16) {
      return { value: `"${buf}\u2026`, end: i, ok: false };
    }
  }
  return { value: `"${buf}`, end: i, ok: false };
}

function readNumber(input: string, start: number): { value: string; end: number } {
  let i = start;
  const n = input.length;
  if (input[i] === "-") i++;
  while (i < n && /[0-9.]/.test(input[i])) i++;
  // exponent
  if (i < n && (input[i] === "e" || input[i] === "E")) {
    i++;
    if (i < n && (input[i] === "+" || input[i] === "-")) i++;
    while (i < n && /[0-9]/.test(input[i])) i++;
  }
  return { value: input.slice(start, i), end: i };
}
