const reKeyed =
  /(?:^|[^a-z0-9])(?:trace[_-]?id|traceid|otel[._]trace[._]id|uber-trace-id)["'\s:=]+([0-9a-f]{16}|[0-9a-f]{32})\b/gi;
const reW3C = /\b00-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}\b/gi;

const labelKeys = new Set(['trace_id', 'traceid', 'trace-id', 'otel.trace_id', 'otel_trace_id']);

export function extractTraceIDs(line: string, labels?: Record<string, string>): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const add = (id?: string) => {
    const norm = (id || '').trim().toLowerCase();
    if ((norm.length !== 16 && norm.length !== 32) || seen.has(norm)) return;
    if (!/^[0-9a-f]+$/.test(norm)) return;
    seen.add(norm);
    out.push(norm);
  };
  for (const m of line.matchAll(reW3C)) add(m[1]);
  for (const m of line.matchAll(reKeyed)) add(m[1]);
  if (labels) {
    for (const [k, v] of Object.entries(labels)) {
      if (!labelKeys.has(k.toLowerCase())) continue;
      add(v);
      const head = v.split(':')[0];
      add(head);
    }
  }
  return out.slice(0, 3);
}
