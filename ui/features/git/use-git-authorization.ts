import { useQuery } from '@tanstack/react-query';
import { readControllerJSON } from '../../lib/api-problem';
import type { components } from '../../lib/api-types';

export const gitProviders = {
  GitHub: { endpoint: '/api/v1/git/authorization', origin: 'https://github.com', path: '/login/oauth/authorize' },
  Bitbucket: { endpoint: '/api/v1/git/bitbucket/authorization', origin: 'https://bitbucket.org', path: '/site/oauth2/authorize' },
};
export type GitProvider = keyof typeof gitProviders;
type GitAuthorization = components['schemas']['GitAuthorizationView'] | components['schemas']['BitbucketAuthorizationView'];

export function useGitAuthorization(userID?: string, provider: GitProvider = 'GitHub') {
  return useQuery({
    queryKey: ['git-authorization', userID, provider],
    enabled: !!userID,
    queryFn: ({ signal }) => readControllerJSON<GitAuthorization>(
      gitProviders[provider].endpoint, { cache: 'no-store', signal }),
    refetchInterval: query => query.state.data?.state === 'refreshing' ? 3000 : false,
  });
}
