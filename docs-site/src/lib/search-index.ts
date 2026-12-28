import { load, type RawData } from '@orama/orama'
import { createTokenizer } from '@orama/tokenizers/mandarin'
import { createSearchAPI } from 'fumadocs-core/search/server'

export const localeMap = {
  en: { language: 'english' },
  zh: {
    components: { tokenizer: createTokenizer() },
    search: { threshold: 0, tolerance: 0 },
  },
}

type Locale = keyof typeof localeMap
type Assets = { fetch(url: string): Promise<Response> }
const servers = new Map<Locale, ReturnType<typeof createSearchAPI>>()

export async function indexedSearch(assets: Assets, locale: Locale) {
  const cached = servers.get(locale)
  if (cached) return cached

  const response = await assets.fetch(`https://assets.local/_next/search/${locale}.json`)
  if (!response.ok) throw new Error(`Missing search index for ${locale}`)
  const data: RawData = await response.json()
  // Restore the build snapshot into Fumadocs' database before its first query.
  const server = createSearchAPI('advanced', {
    ...localeMap[locale],
    indexes: [],
    plugins: [{ name: 'docs-index', afterCreate: db => load(db, data) }],
  })
  servers.set(locale, server)
  return server
}
