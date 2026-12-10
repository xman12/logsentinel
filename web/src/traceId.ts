const reSentry = /sentry-trace["'\s:=]+([0-9a-f]{32})-([0-9a-f]{16})/i;
const reRequest = /(?:x-request-id|request[_-]?id|x-correlation-id|correlation[_-]?id)["'\s:=]+([A-Za-z0-9_.:-]{6,80})/i;
const reJaeger =
  /(?:^|[^a-z0-9])(?:trace[_-]?id|traceid|otel[._]trace[._]id|uber-trace-id)["'\s:=]+([0-9a-f]{16}|[0-9a-f]{32})\b/gi;
const reW3C = /\b00-([0-9a-f]{32})-[0-9a-f]{16}-[0-9a-f]{2}\b/i;

export function correlationLabel(line: string, labels?: Record<string, string>): string | null {
  const text = `${line}\n${labels ? Object.entries(labels).map(([k, v]) => `${k}=${v}`).join(' ') : ''}`;
  if (reW3C.test(text) || hasJaegerKey(text)) return 'Трейс';
  if (reSentry.test(text)) return 'Sentry-trace';
  const req = text.match(reRequest);
  if (req) return `Тег ${req[1].slice(0, 12)}`;
  return null;
}

function hasJaegerKey(text: string): boolean {
  reJaeger.lastIndex = 0;
  let m: RegExpExecArray | null;
  while ((m = reJaeger.exec(text))) {
    const start = m.index;
    const prefix = text.slice(Math.max(0, start - 8), start).toLowerCase();
    if (prefix.includes('sentry')) continue;
    return true;
  }
  return false;
}
