import React from 'react';
import {translate} from '@docusaurus/Translate';

// Soon marks a feature the documentation mentions but the server does not support yet.
// It is available in every page as <Soon />, without import (see src/theme/MDXComponents).
export default function Soon(): React.ReactElement {
  const label = translate({id: 'badge.soon', message: 'Soon', description: 'Badge of a feature not supported yet'});
  const title = translate({
    id: 'badge.soon.title',
    message: 'Not supported yet: planned for a later version',
    description: 'Tooltip of the Soon badge',
  });
  return (
    <span className="badge badge--warning soon-badge" title={title}>
      {label}
    </span>
  );
}
