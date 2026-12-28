'use client'

import { FrameworkProvider, type Framework } from 'fumadocs-core/framework'
import { RootProvider } from 'fumadocs-ui/provider/base'
import Image from 'next/image'
import Link from 'next/link'
import { useParams, usePathname, useRouter } from 'next/navigation'
import type { ReactNode } from 'react'

const SEARCH_API = '/api/search'

type I18nProp = Parameters<typeof RootProvider>[0]['i18n']

// Static rendering sees /en/... while the browser sees the public URL.
// Fumadocs must select the same sidebar and footer links during hydration.
function useDocsPathname() {
  return usePathname().replace(/^\/en(?=\/|$)/, '') || '/'
}

export function DocsProviders({ i18n, children }: { i18n: I18nProp; children: ReactNode }) {
  return (
    <FrameworkProvider
      usePathname={useDocsPathname}
      useParams={useParams}
      useRouter={useRouter}
      Link={Link as Framework['Link']}
      Image={Image as Framework['Image']}
    >
      <RootProvider i18n={i18n} search={{ options: { api: SEARCH_API } }}>
        {children}
      </RootProvider>
    </FrameworkProvider>
  )
}
