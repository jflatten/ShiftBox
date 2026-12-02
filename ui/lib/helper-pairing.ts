import type { operations } from './api-types';

type Approval = operations['approveWorkspaceSSHHelper']['requestBody']['content']['application/json'];
export type PendingPairing = { request: Approval; version: 1 | 2; deadline: number };

const storageKey = 'shiftbox:pending-helper';
const lifetime = 5 * 60 * 1000;
const statePattern = /^[A-Za-z0-9._~-]{22,128}$/;
const proofPattern = /^[A-Za-z0-9_-]{43}$/;
const callbackPattern = /^http:\/\/127\.0\.0\.1:([1-9][0-9]{0,4})\/callback$/;

function validRequest(value: unknown): value is Approval {
  if (!value || typeof value !== 'object') return false;
  const { state, challenge, redirectUri } = value as Partial<Approval>;
  const port = typeof redirectUri === 'string' && callbackPattern.exec(redirectUri)?.[1];
  return Object.keys(value).length === 3 && typeof state === 'string' && statePattern.test(state) &&
    typeof challenge === 'string' && proofPattern.test(challenge) && !!port && Number(port) <= 65535;
}

function readStoredPairing(): PendingPairing | null {
  const stored = window.sessionStorage.getItem(storageKey);
  if (stored === null) return null;
  const value: unknown = JSON.parse(stored);
  if (value && typeof value === 'object') {
    const { request, version, deadline } = value as Partial<PendingPairing>;
    if (Object.keys(value).length === 3 && validRequest(request) && (version === 1 || version === 2) &&
        typeof deadline === 'number' && Number.isSafeInteger(deadline)) return { request, version, deadline };
  }
  return null;
}

export function clearHelperPairing() {
  try { window.sessionStorage.removeItem(storageKey); } catch { /* Unavailable storage cannot be resumed. */ }
}

export function resumeHelperPairing(now = Date.now()): PendingPairing | null {
  try {
    const pending = readStoredPairing();
    if (pending && pending.deadline > now && pending.deadline <= now + lifetime) return pending;
  } catch { /* Invalid or inaccessible tab state requires a fresh helper request. */ }
  clearHelperPairing();
  return null;
}

/** Capture only the native helper's public fields. Its proof verifier stays on the workstation. */
export function resolveHelperPairing(query: string, now = Date.now()): PendingPairing | null {
  const params = new URLSearchParams(query);
  if (params.size === 1 && params.get('resume') === '1') return resumeHelperPairing(now);
  const request = { state: params.get('state'), challenge: params.get('challenge'), redirectUri: params.get('redirectUri') };
  const version = params.has('pairingVersion') || params.has('expiresAt') ? 2 : 1;
  if (!validRequest(request) || params.size !== (version === 2 ? 5 : 3)) return null;
  let deadline = now + lifetime;
  if (version === 2) {
    const seconds = params.get('expiresAt') ?? '';
    const nativeDeadline = Number(seconds) * 1000;
    if (params.get('pairingVersion') !== '2' || !/^[1-9]\d*$/.test(seconds) ||
        !Number.isSafeInteger(nativeDeadline) || nativeDeadline <= now) return null;
    deadline = Math.min(deadline, nativeDeadline);
  }
  try {
    const previous = readStoredPairing();
    if (previous?.request.state === request.state) {
      if (previous.version !== version || previous.request.challenge !== request.challenge ||
          previous.request.redirectUri !== request.redirectUri) return null;
      deadline = Math.min(deadline, previous.deadline);
      if (deadline <= now) {
        clearHelperPairing();
        return null;
      }
    }
    const pending = { request, version, deadline } satisfies PendingPairing;
    window.sessionStorage.setItem(storageKey, JSON.stringify(pending));
    return pending;
  } catch {
    clearHelperPairing();
    return null;
  }
}
