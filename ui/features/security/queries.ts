import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import type { components } from '../../lib/api-types';
import { readProblem } from '../../lib/api-problem';

type Models = components['schemas'];
export type Health = Models['SecurityWorkspace'];
export type Finding = Models['SecurityAlert'];
export type Page = Models['SecurityPage'];
export type Occurrence = Models['SecurityOccurrence'];
export type Settings = Models['SecuritySettings'];
export const base = '/api/v1/admin/security';

export function useSecurity<T>(user: string, path: string, enabled = true) {
  const client = useQueryClient();
  return useQuery<T>({
    queryKey: ['security', user, path], enabled, retry: false, gcTime: 0, refetchOnWindowFocus: false,
    queryFn: async ({ signal }) => {
      const response = await fetch(path, { signal, cache: 'no-store' });
      if ([401, 403].includes(response.status)) {
        void client.invalidateQueries({ queryKey: ['session'] });
      }
      if (!response.ok) throw await readProblem(response);
      return response.json();
    },
  });
}

// Changes carry no evidence. While paused only the comparison query advances.
export function useUpdates(user: string, paused: boolean) {
  const client = useQueryClient();
  const [offline, setOffline] = useState(false);
  useEffect(() => {
    let closed = false;
    let source: EventSource | undefined;
    let retry: ReturnType<typeof setTimeout>;
    const refresh = () => {
      if (closed) return;
      void client.invalidateQueries({ queryKey: ['security', user], predicate: q => {
        const path = String(q.queryKey[2]);
        // A commit's file list cannot change with new security events.
        return path !== base + '/settings' && !path.startsWith(base + '/rulesets') && (!paused || path.startsWith(base + '/overview?'));
      } });
    };
    const connect = () => {
      source = new EventSource(base + '/events');
      source.addEventListener('change', () => { setOffline(false); refresh(); });
      source.onerror = () => {
        source?.close();
        if (closed) return;
        setOffline(true);
        void client.invalidateQueries({ queryKey: ['session'] });
        retry = setTimeout(connect, 1500);
      };
    };
    connect();
    const interval = setInterval(refresh, 30000);
    return () => { closed = true; source?.close(); clearTimeout(retry); clearInterval(interval); };
  }, [client, user, paused]);
  return offline;
}
