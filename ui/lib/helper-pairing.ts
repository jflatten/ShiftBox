import type { operations } from './api-types';

type Approval = operations['approveWorkspaceSSHHelper']['requestBody']['content']['application/json'];
export type PendingPairing = { request: Approval; version: 1 | 2 | 3 | 4; deadline: number };

const storageKey = 'shiftbox:pending-helper';
const lifetime = 5 * 60 * 1000;
const statePattern = /^[A-Za-z0-9._~-]{22,128}$/;
const proofPattern = /^[A-Za-z0-9_-]{43}$/;
const callbackPattern = /^http:\/\/127\.0\.0\.1:([1-9][0-9]{0,4})\/callback$/;

export const managedPairingCallback = 'com.shiftbox.local-helper://pairing/callback';

function validRequest(value: unknown, version: PendingPairing['version']): value is Approval {
  if (!value || typeof value !== 'object') return false;
  const { state, challenge, redirectUri, pairingVersion, deviceName } = value as Partial<Approval>;
  if (typeof state !== 'string' || !statePattern.test(state) ||
      typeof challenge !== 'string' || !proofPattern.test(challenge)) return false;
  if (version === 4) {
    return Object.keys(value).length === 5 && pairingVersion === 4 && redirectUri === managedPairingCallback &&
      typeof deviceName === 'string' && deviceName.length > 0 && deviceName.trim() === deviceName &&
      !/\p{Cc}/u.test(deviceName) && new Blob([deviceName]).size <= 128;
  }
  if (version === 3) {
    return Object.keys(value).length === 4 && pairingVersion === 3 && redirectUri === managedPairingCallback;
  }
  const port = typeof redirectUri === 'string' && callbackPattern.exec(redirectUri)?.[1];
  return Object.keys(value).length === 3 && !!port && Number(port) <= 65535;
}

function readStoredPairing(): PendingPairing | null {
  const stored = window.sessionStorage.getItem(storageKey);
  if (stored === null) return null;
  const value: unknown = JSON.parse(stored);
  if (value && typeof value === 'object') {
    const { request, version, deadline } = value as Partial<PendingPairing>;
    if (Object.keys(value).length === 3 && (version === 1 || version === 2 || version === 3 || version === 4) && validRequest(request, version) &&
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
  const wireVersion = params.get('pairingVersion');
  if (wireVersion !== null && wireVersion !== '2' && wireVersion !== '3' && wireVersion !== '4') return null;
  const version = wireVersion === '4' ? 4 : wireVersion === '3' ? 3 : wireVersion === '2' ? 2 : 1;
  const request = { state: params.get('state'), challenge: params.get('challenge'), redirectUri: params.get('redirectUri'),
    ...(version >= 3 ? { pairingVersion: version } : {}), ...(version === 4 ? { deviceName: params.get('deviceName') } : {}) };
  if (!validRequest(request, version) || params.size !== (version === 4 ? 6 : version === 1 ? 3 : 5)) return null;
  let deadline = now + lifetime;
  if (version !== 1) {
    const seconds = params.get('expiresAt') ?? '';
    const nativeDeadline = Number(seconds) * 1000;
    if (!/^[1-9]\d*$/.test(seconds) ||
        !Number.isSafeInteger(nativeDeadline) || nativeDeadline <= now) return null;
    deadline = Math.min(deadline, nativeDeadline);
  }
  try {
    const previous = readStoredPairing();
    if (previous?.request.state === request.state) {
      if (previous.version !== version || previous.request.challenge !== request.challenge ||
          previous.request.redirectUri !== request.redirectUri || previous.request.deviceName !== request.deviceName) return null;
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
