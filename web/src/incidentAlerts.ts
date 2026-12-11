import { useCallback, useEffect, useState } from 'react';
import { api } from './api';

const SEEN_KEY = 'logsentinel.alerts.seenIds';
const READY_KEY = 'logsentinel.alerts.ready';
const SOUND_KEY = 'logsentinel.alerts.sound';
const POLL_MS = 10_000;
const SEEN_LIMIT = 400;
const FETCH_LIMIT = 100;

type AlertLevel = 'critical' | 'high';

interface AlertSnapshot {
  unseen: number;
  hasCritical: boolean;
  soundOn: boolean;
}

const known = new Set<string>(loadSeen());
let ready = loadReady();
let soundOn = loadSound();
let unseen = 0;
let hasCritical = false;
let pollChain: Promise<void> = Promise.resolve();
let watchers = 0;
let timer: number | null = null;
let generation = 0;

const listeners = new Set<() => void>();

let audioCtx: AudioContext | null = null;
let queuedLevel: AlertLevel | null = null;

let titleTimer: number | null = null;
let baseTitle = '';
let titleRunning = false;
let iconLink: HTMLLinkElement | null = null;
let iconCreated = false;
let iconOriginal = '';
let iconCritical = '';
let iconHigh = '';

function loadSeen(): string[] {
  try {
    const raw = localStorage.getItem(SEEN_KEY);
    const parsed = raw ? JSON.parse(raw) : [];
    return Array.isArray(parsed) ? parsed.filter((id) => typeof id === 'string') : [];
  } catch {
    return [];
  }
}

function loadReady(): boolean {
  try {
    return localStorage.getItem(READY_KEY) === '1';
  } catch {
    return false;
  }
}

function loadSound(): boolean {
  try {
    return localStorage.getItem(SOUND_KEY) !== '0';
  } catch {
    return true;
  }
}

function persistSeen() {
  const ids = Array.from(known).slice(-SEEN_LIMIT);
  known.clear();
  ids.forEach((id) => known.add(id));
  try {
    localStorage.setItem(SEEN_KEY, JSON.stringify(ids));
    localStorage.setItem(READY_KEY, '1');
  } catch {
    // Private mode and quota errors still keep the in-memory set.
  }
}

function remember(ids: string[]) {
  ids.forEach((id) => {
    known.delete(id);
    known.add(id);
  });
  ready = true;
  persistSeen();
}

function readSnap(): AlertSnapshot {
  return { unseen, hasCritical, soundOn };
}

function emit() {
  listeners.forEach((listener) => listener());
}

function audioConstructor(): typeof AudioContext | null {
  const w = window as Window & { webkitAudioContext?: typeof AudioContext };
  return window.AudioContext || w.webkitAudioContext || null;
}

function context(): AudioContext | null {
  const Ctor = audioConstructor();
  if (!Ctor) return null;
  if (!audioCtx) audioCtx = new Ctor();
  return audioCtx;
}

function tone(ctx: AudioContext, freq: number, when: number, duration: number, peak: number) {
  const osc = ctx.createOscillator();
  const gain = ctx.createGain();
  osc.type = 'triangle';
  osc.frequency.setValueAtTime(freq, when);
  gain.gain.setValueAtTime(0.0001, when);
  gain.gain.exponentialRampToValueAtTime(peak, when + 0.02);
  gain.gain.exponentialRampToValueAtTime(0.0001, when + duration);
  osc.connect(gain);
  gain.connect(ctx.destination);
  osc.start(when);
  osc.stop(when + duration + 0.02);
}

function playNow(ctx: AudioContext, level: AlertLevel) {
  const t = ctx.currentTime + 0.02;
  if (level === 'critical') {
    tone(ctx, 880, t, 0.12, 0.09);
    tone(ctx, 988, t + 0.16, 0.12, 0.09);
    tone(ctx, 1174, t + 0.34, 0.2, 0.11);
    return;
  }
  tone(ctx, 698, t, 0.14, 0.07);
  tone(ctx, 880, t + 0.18, 0.18, 0.08);
}

export function unlockAlertSound() {
  const ctx = context();
  if (!ctx) return;
  if (ctx.state === 'suspended') void ctx.resume();
  if (!queuedLevel || ctx.state !== 'running') return;
  const level = queuedLevel;
  queuedLevel = null;
  playNow(ctx, level);
}

function playAlert(level: AlertLevel) {
  if (!soundOn) {
    queuedLevel = null;
    return;
  }
  const ctx = context();
  if (!ctx || ctx.state !== 'running') {
    queuedLevel = level === 'critical' || queuedLevel === 'critical' ? 'critical' : level;
    if (ctx?.state === 'suspended') {
      void ctx.resume().then(() => unlockAlertSound());
    }
    return;
  }
  queuedLevel = null;
  playNow(ctx, level);
}

function alertWord(count: number, critical: boolean): string {
  const n = Math.abs(count) % 100;
  const n1 = n % 10;
  const teen = n > 10 && n < 20;
  if (critical) {
    if (!teen && n1 === 1) return 'критический';
    return 'критических';
  }
  if (!teen && n1 === 1) return 'высокий';
  return 'высоких';
}

function drawIcon(color: string): string {
  const canvas = document.createElement('canvas');
  canvas.width = 32;
  canvas.height = 32;
  const g = canvas.getContext('2d');
  if (!g) return '';
  g.fillStyle = color;
  g.beginPath();
  g.arc(16, 16, 15, 0, Math.PI * 2);
  g.fill();
  g.fillStyle = '#ffffff';
  g.font = 'bold 20px sans-serif';
  g.textAlign = 'center';
  g.textBaseline = 'middle';
  g.fillText('!', 16, 17);
  return canvas.toDataURL('image/png');
}

function blankIcon(): string {
  const canvas = document.createElement('canvas');
  canvas.width = 32;
  canvas.height = 32;
  return canvas.toDataURL('image/png');
}

function ensureIcon() {
  if (!iconCritical) iconCritical = drawIcon('#ef4444');
  if (!iconHigh) iconHigh = drawIcon('#f97316');
  if (iconLink) return;
  const existing = document.querySelector<HTMLLinkElement>('link[rel="icon"]');
  if (existing) {
    iconLink = existing;
    iconOriginal = existing.href;
    return;
  }
  iconLink = document.createElement('link');
  iconLink.rel = 'icon';
  document.head.appendChild(iconLink);
  iconCreated = true;
  iconOriginal = blankIcon();
}

function setIcon(href: string) {
  ensureIcon();
  if (iconLink) iconLink.href = href;
}

export function browserTabInactive() {
  return document.hidden || !document.hasFocus();
}

export function startTitleAlert(count: number, critical: boolean) {
  const alertTitle = `${critical ? '🔴' : '🟠'} ${count} ${alertWord(count, critical)} — LogSentinel`;
  const icon = critical ? iconCritical || drawIcon('#ef4444') : iconHigh || drawIcon('#f97316');
  if (!titleRunning) {
    baseTitle = document.title;
    titleRunning = true;
  }
  if (titleTimer) window.clearInterval(titleTimer);
  let on = true;
  const apply = () => {
    document.title = on ? alertTitle : baseTitle || 'LogSentinel';
    setIcon(on ? icon : iconOriginal);
    on = !on;
  };
  apply();
  titleTimer = window.setInterval(apply, 900);
}

export function stopTitleAlert() {
  if (titleTimer) window.clearInterval(titleTimer);
  titleTimer = null;
  titleRunning = false;
  if (baseTitle) document.title = baseTitle;
  if (iconLink) {
    if (iconCreated) {
      iconLink.remove();
      iconLink = null;
      iconCreated = false;
    } else if (iconOriginal) {
      iconLink.href = iconOriginal;
    }
  }
}

function syncTitle() {
  if (!browserTabInactive()) {
    stopTitleAlert();
    return;
  }
  if (unseen > 0) startTitleAlert(unseen, hasCritical);
}

function noteArrivals(level: AlertLevel, count: number) {
  unseen += count;
  if (level === 'critical') hasCritical = true;
  emit();
  playAlert(level);
  if (browserTabInactive()) startTitleAlert(unseen, hasCritical);
}

export function acknowledgeAlerts() {
  if (unseen === 0 && !hasCritical) return;
  unseen = 0;
  hasCritical = false;
  emit();
}

export function toggleAlertSound() {
  soundOn = !soundOn;
  if (!soundOn) queuedLevel = null;
  try {
    localStorage.setItem(SOUND_KEY, soundOn ? '1' : '0');
  } catch {
    // Ignore storage failures; the in-memory flag still applies.
  }
  if (soundOn) unlockAlertSound();
  emit();
}

function poll(gen: number) {
  pollChain = pollChain
    .then(async () => {
      if (gen !== generation) return;
      const [critical, high] = await Promise.all([
        api.listIncidents({ status: 'open', severity: 'critical', limit: FETCH_LIMIT }),
        api.listIncidents({ status: 'open', severity: 'high', limit: FETCH_LIMIT }),
      ]);
      if (gen !== generation) return;
      const rows = [...(critical || []), ...(high || [])].filter(
        (row) => row && (row.severity === 'critical' || row.severity === 'high') && row.id
      );
      if (!ready) {
        remember(rows.map((row) => row.id));
        return;
      }
      const newcomers = rows.filter((row) => !known.has(row.id));
      remember(rows.map((row) => row.id));
      if (newcomers.length === 0) return;
      const level: AlertLevel = newcomers.some((row) => row.severity === 'critical') ? 'critical' : 'high';
      noteArrivals(level, newcomers.length);
    })
    .catch(() => {
      // A failed poll must not mark existing incidents as seen.
    });
}

function startIncidentWatch(): () => void {
  const gen = ++generation;
  watchers += 1;
  const tick = () => {
    if (gen !== generation) return;
    poll(gen);
  };
  const onFocusChange = () => {
    window.setTimeout(syncTitle, 50);
  };
  if (watchers === 1) {
    document.addEventListener('pointerdown', unlockAlertSound);
    document.addEventListener('visibilitychange', syncTitle);
    window.addEventListener('focus', onFocusChange);
    window.addEventListener('blur', onFocusChange);
    tick();
    timer = window.setInterval(tick, POLL_MS);
  }
  return () => {
    watchers -= 1;
    if (watchers > 0) return;
    generation += 1;
    if (timer) window.clearInterval(timer);
    timer = null;
    document.removeEventListener('pointerdown', unlockAlertSound);
    document.removeEventListener('visibilitychange', syncTitle);
    window.removeEventListener('focus', onFocusChange);
    window.removeEventListener('blur', onFocusChange);
    stopTitleAlert();
  };
}

export function useIncidentAlerts() {
  const [snap, setSnap] = useState<AlertSnapshot>(readSnap);
  useEffect(() => {
    const pull = () => setSnap(readSnap());
    listeners.add(pull);
    return () => {
      listeners.delete(pull);
    };
  }, []);
  useEffect(() => startIncidentWatch(), []);
  const acknowledge = useCallback(() => acknowledgeAlerts(), []);
  const toggleSound = useCallback(() => toggleAlertSound(), []);
  return {
    unseen: snap.unseen,
    hasCritical: snap.hasCritical,
    soundOn: snap.soundOn,
    acknowledge,
    toggleSound,
  };
}
