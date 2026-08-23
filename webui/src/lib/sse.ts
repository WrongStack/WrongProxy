// Tolerant SSE unwrapper used by both JsonView (for body pretty-printing)
// and RequestDetail (for tool-call extraction). The behavior: when the input
// is *not* an SSE stream, return it unchanged. When it is, keep the payload
// of every `data:` frame that yields a JSON object (or falls back to the
// raw text). A single malformed frame never blanks the whole stream.

export type SseFrame = { raw: string; parsed?: unknown };

const DATA_LINE = /^data:\s?(.*)$/;

export function isSseStream(s: string): boolean {
  // Cheap positive test: any line that begins with `data:` (allowing leading
  // whitespace, which the regex above already covers). Avoids matching the
  // literal substring "data:" inside an unrelated JSON value.
  return s ? /^[\s\r\n]*data:/.test(s) || /\r?\ndata:/.test(s) : false;
}

export function unwrapSSE(s: string): { frames: SseFrame[]; changed: boolean } {
  if (!s) return { frames: [], changed: false };
  if (!isSseStream(s)) return { frames: [], changed: false };
  const lines = s.split(/\r?\n/);
  const frames: SseFrame[] = [];
  for (const line of lines) {
    const m = line.match(DATA_LINE);
    if (!m) continue;
    const payload = m[1].trim();
    if (!payload || payload === "[DONE]") continue;
    try {
      frames.push({ raw: payload, parsed: JSON.parse(payload) });
    } catch {
      frames.push({ raw: payload });
    }
  }
  if (frames.length === 0) return { frames: [], changed: false };
  return { frames, changed: true };
}

// Render unwrapped frames back to a single string for pretty-printing.
// Tries the parsed form first (always when every frame parsed), then
// falls back to a raw join so a partial stream still produces something
// readable.
export function framesToString(frames: SseFrame[]): string {
  if (frames.length === 0) return "";
  const allParsed = frames.every((f) => "parsed" in f && f.parsed !== undefined);
  if (allParsed) {
    try {
      const arr = frames.map((f) => f.parsed);
      return JSON.stringify(arr, null, 2);
    } catch {
      /* fall through */
    }
  }
  return frames.map((f) => f.raw).join(",\n");
}
