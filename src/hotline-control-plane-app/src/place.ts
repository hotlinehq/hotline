import type { Membership, Organization } from './read.ts';

// Place is the organization a page is about, and what its user may do there.
export interface Place {
  organization: Organization;
  isAdmin: boolean;
  // of gives the address of a page of the organization.
  of: (page: string) => string;
}

export function placeOf({ organization, role }: Membership): Place {
  return {
    organization,
    isAdmin: role === 'admin',
    of: (page) => `/organizations/${organization.id}/${page}`,
  };
}
