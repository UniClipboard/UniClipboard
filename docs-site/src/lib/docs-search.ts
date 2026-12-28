import { createFromSource } from 'fumadocs-core/search/server'
import { localeMap } from './search-index'
import { source } from './source'

export const docsSearchServer = createFromSource(source, {
  localeMap,
  // Queries rank by relevance and never sort on document fields.
  sort: { enabled: false },
})
