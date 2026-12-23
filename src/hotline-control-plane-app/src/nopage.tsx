import type { JSX } from 'react';
import { Link } from './address.tsx';
import { Title } from './parts.tsx';

// NoPage does not tell whether there is such a page for somebody else.
export function NoPage(): JSX.Element {
  return (
    <>
      <Title>No such page</Title>
      <p>
        It is not here, or not for you. <Link to="/">Go to the first page</Link>
      </p>
    </>
  );
}
