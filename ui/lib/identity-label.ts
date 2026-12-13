/** Render the provider recorded at admission, including generic OIDC accounts. */
export function identityProviderLabel(kind?: string) {
  switch (kind) {
    case 'google': return 'Google Workspace';
    case 'microsoft': return 'Microsoft Entra';
    case 'oidc': return 'OpenID Connect';
    default: return 'Organization sign-in';
  }
}

/** External accounts can have a verified provider identity without a contact address. */
export function accountLabel(person: {displayName?: string | null; primaryEmail?: string}) {
  return person.displayName || person.primaryEmail || 'User (name unavailable)';
}
