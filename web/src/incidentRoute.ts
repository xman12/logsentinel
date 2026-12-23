const INCIDENT_PATH = /^\/incidents\/([^/]+)\/?$/;

export function incidentPath(id: string): string {
  return `/incidents/${encodeURIComponent(id)}`;
}

export function incidentUrl(id: string): string {
  return `${window.location.origin}${incidentPath(id)}`;
}

export function parseIncidentId(pathname = window.location.pathname): string | null {
  const match = pathname.match(INCIDENT_PATH);
  if (!match) return null;
  try {
    return decodeURIComponent(match[1]);
  } catch {
    return match[1];
  }
}

export function isIncidentsPath(pathname = window.location.pathname): boolean {
  return pathname === '/' || pathname === '/incidents' || pathname === '/incidents/' || parseIncidentId(pathname) !== null;
}

export function setIncidentRoute(id: string | null, replace = false): void {
  const next = id ? incidentPath(id) : '/incidents';
  if (window.location.pathname === next) return;
  const method = replace ? 'replaceState' : 'pushState';
  window.history[method]({ incidentId: id }, '', next);
}

export function setListRoute(replace = false): void {
  if (window.location.pathname === '/' || window.location.pathname === '/incidents') return;
  const method = replace ? 'replaceState' : 'pushState';
  window.history[method]({}, '', '/incidents');
}

async function writeClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Fall through to the textarea path when the page is not allowed to use the async clipboard.
  }
  try {
    const area = document.createElement('textarea');
    area.value = text;
    area.setAttribute('readonly', '');
    area.style.position = 'fixed';
    area.style.left = '-9999px';
    document.body.appendChild(area);
    area.select();
    const ok = document.execCommand('copy');
    area.remove();
    return ok;
  } catch {
    return false;
  }
}

export async function copyIncidentLink(id: string): Promise<boolean> {
  return writeClipboard(incidentUrl(id));
}
