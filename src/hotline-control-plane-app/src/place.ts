import type { Membership, Organization } from './read.ts';

// Place is the organization a page is about, and what its user may do there.
export interface Place {
  organization: Organization;
  isAdmin: boolean;
  // hasOwnLogin says that a password opens nothing here.
  hasOwnLogin: boolean;
  // of gives the address of a page of the organization.
  of: (page: string) => string;
}

export function placeOf({ organization, role, loginName }: Membership): Place {
  return {
    organization,
    isAdmin: role === 'admin',
    hasOwnLogin: loginName !== undefined,
    of: (page) => `/organizations/${organization.id}/${page}`,
  };
}
