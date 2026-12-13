import { useQuery } from '@tanstack/react-query';
import type { components } from '../../lib/api-types';
import { readProblem } from '../../lib/api-problem';

export type Person = components['schemas']['User'];

export function usePeople(userId: string | undefined, allowed: boolean) {
  return useQuery<Person[]>({
    queryKey: ['people', userId],
    enabled: allowed,
    queryFn: async ({ signal }) => {
      const response = await fetch('/api/v1/admin/users', { signal, cache: 'no-store' });
      if (!response.ok) throw await readProblem(response);
      return response.json();
    },
  });
}

// An explicit link binds one reviewed incoming identity to the current target version.
export async function linkIdentity(pending: Person, target: Person, csrfToken: string, changeId?: string) {
  const response = await fetch('/api/v1/admin/users/' + encodeURIComponent(pending.id) + '/link-identity', {
    method: 'POST', cache: 'no-store',
    headers: { 'Content-Type': 'application/json', 'If-Match': '"' + pending.version + '"', 'X-CSRF-Token': csrfToken },
    body: JSON.stringify({ targetId: target.id, targetVersion: target.version, ...(changeId ? { changeId } : {}) }),
  });
  if (!response.ok) throw await readProblem(response);
}
