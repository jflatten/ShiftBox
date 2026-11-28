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
