import type { MetadataRoute } from 'next'
import { getSiteUrl } from '@/lib/shared'

export default function robots(): MetadataRoute.Robots {
  return {
    rules: { userAgent: '*', allow: '/' },
    sitemap: new URL('/sitemap.xml', getSiteUrl()).href,
  }
}
