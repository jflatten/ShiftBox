import { clearHelperPairing, resolveHelperPairing, resumeHelperPairing } from './helper-pairing';

const now = 1800000000000;
const request = { state: 's'.repeat(30), challenge: 'A'.repeat(43), redirectUri: 'http://127.0.0.1:43210/callback' };
const legacy = new URLSearchParams(request).toString();
const version2 = legacy + '&pairingVersion=2&expiresAt=' + (now / 1000 + 90);

afterEach(() => { sessionStorage.clear(); jest.restoreAllMocks(); });

// Reload and sign-in must preserve the first local deadline or the earlier native expiry.
test.each([[legacy, 1, 300], [version2, 2, 90]] as const)('bounds version %s on reload and resume', (query, version, seconds) => {
  const expected = { request, version, deadline: now + seconds * 1000 };
  expect(resolveHelperPairing(query, now)).toEqual(expected);
  expect(resolveHelperPairing(query, now + 20000)).toEqual(expected);
  expect(resolveHelperPairing('resume=1', now + 30000)).toEqual(expected);
  expect(resumeHelperPairing(expected.deadline)).toBeNull();
  expect(sessionStorage.length).toBe(0);
});

// Partial or duplicated metadata, expired helpers and alternate callback destinations cannot create intent.
test.each([
  legacy + '&pairingVersion=2', version2 + '&expiresAt=100', version2.replace('Version=2', 'Version=3'),
  legacy + '&challenge=x', legacy.replace('127.0.0.1', 'localhost'), legacy.replace('43210', '65536'),
  version2.replace(String(now / 1000 + 90), String(now / 1000)),
])('rejects malformed or expired pairing link %s', query => {
  expect(resolveHelperPairing(query, now)).toBeNull();
  expect(sessionStorage.length).toBe(0);
});

// Revalidate the stored tuple rather than trusting session storage at submit time.
test('rejects altered, consumed and unavailable tab state', () => {
  expect(resolveHelperPairing('resume=1', now)).toBeNull();
  resolveHelperPairing(version2, now);
  const key = sessionStorage.key(0)!;
  sessionStorage.setItem(key, sessionStorage.getItem(key)!.replace('127.0.0.1', 'localhost'));
  expect(resumeHelperPairing(now)).toBeNull();
  resolveHelperPairing(version2, now);
  clearHelperPairing();
  expect(resumeHelperPairing(now)).toBeNull();
  jest.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('Storage disabled'); });
  expect(resolveHelperPairing(version2, now)).toBeNull();
});

// A managed session must carry the original request across Dex, while refusing alternative callback destinations.
test('resumes only the exact managed callback and version through sign-in', () => {
  const redirectUri = 'com.shiftbox.local-helper://pairing/callback';
  const managed = { ...request, redirectUri };
  const fields = { ...managed, pairingVersion: '3', expiresAt: String(now / 1000 + 90) };
  for (const changes of [{ pairingVersion: '2' }, { redirectUri: request.redirectUri }, { redirectUri: redirectUri + '?' },
    { redirectUri: redirectUri + '#' }, { redirectUri: redirectUri + '/other' }, { redirectUri: 'com.shiftbox.local-helper://other/callback' }]) {
    expect(resolveHelperPairing(new URLSearchParams({ ...fields, ...changes }).toString(), now)).toBeNull();
  }
  const initial = resolveHelperPairing(new URLSearchParams(fields).toString(), now);
  expect(initial).toMatchObject({ version: 3, request: managed });
  expect(resolveHelperPairing('resume=1', now + 20_000)).toEqual(initial);
  expect(resumeHelperPairing(now + 91_000)).toBeNull();
});

// Resuming durable consent must bind the same device name and proof to the managed callback.
test('retains the durable device name across login and rejects a substituted name', () => {
  const fields = { ...request, redirectUri: 'com.shiftbox.local-helper://pairing/callback', pairingVersion: '4',
    expiresAt: String(now / 1000 + 90), deviceName: 'Alex’s Mac' };
  const initial = resolveHelperPairing(new URLSearchParams(fields).toString(), now);
  expect(initial).toMatchObject({ version: 4, request: { deviceName: fields.deviceName, pairingVersion: 4 } });
  expect(resolveHelperPairing('resume=1', now + 1000)).toEqual(initial);
  for (const deviceName of ['Other Mac', '', '  ', 'Desk\nMac', 'x'.repeat(129)]) {
    expect(resolveHelperPairing(new URLSearchParams({ ...fields, deviceName }).toString(), now)).toBeNull();
  }
});
