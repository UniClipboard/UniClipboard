import { isMarkdownPreferred } from 'fumadocs-core/negotiation'
import pages from './.open-next/pages.json'

// Only serve known, fully prerendered representations. OpenNext owns all
// dynamic routes, redirects, query-dependent rendering and unknown segments.
async function prerendered(request, assets) {
  if (request.method !== 'GET' && request.method !== 'HEAD') return
  const url = new URL(request.url)
  const { pathname } = url
  if (pathname === '/api/search') {
    const locale = url.searchParams.get('locale') ?? 'en'
    if (!url.searchParams.get('query') || (locale !== 'en' && locale !== 'zh')) {
      return Response.json([])
    }
    const { indexedSearch } = await import('./src/lib/search-index.ts')
    return (await indexedSearch(assets, locale)).GET(request)
  }

  const mdx = pathname.endsWith('.mdx')
  const page = pages[mdx ? pathname.slice(0, -4) : pathname]
  if (!page) return

  const { headers } = request
  const rsc = headers.get('rsc') === '1'
  const segment = headers.get('next-router-segment-prefetch')
  if (headers.has('next-action') || headers.has('range')) return
  if (rsc) url.searchParams.delete('_rsc')
  if (url.search || (segment && !rsc)) return

  const markdown = mdx || (pathname !== '/' && isMarkdownPreferred(request))
  const responseHeaders = new Headers({
    'Cache-Control': 'private, no-cache',
    Vary: 'Accept, RSC, Next-Router-State-Tree, Next-Router-Prefetch, Next-Router-Segment-Prefetch',
  })
  if (markdown) {
    url.pathname = '/llms.mdx' + page.route + '/content.md'
    responseHeaders.set('Content-Type', 'text/markdown')
  } else {
    let variant = rsc ? 'rsc' : 'html'
    if (segment) {
      const index = page.segmentPaths.indexOf(segment)
      if (index < 0) return
      variant = String(index)
      responseHeaders.set('x-nextjs-postponed', '2')
    } else if (page.stale) {
      responseHeaders.set('x-nextjs-stale-time', page.stale)
    }
    if (rsc && pathname !== page.route) responseHeaders.set('x-nextjs-rewritten-path', page.route)
    responseHeaders.set('x-nextjs-prerender', '1')
    responseHeaders.set('Content-Type', rsc ? 'text/x-component' : 'text/html; charset=utf-8')
    url.pathname = '/_next/docs' + page.route + '.' + variant + '.txt'
  }

  const asset = await assets.fetch(url, { method: request.method })
  if (asset.status === 200) return new Response(asset.body, { headers: responseHeaders })
}

const worker = {
  async fetch(request, env, ctx) {
    const response = await prerendered(request, env.ASSETS)
    if (response) return response
    const { default: next } = await import('./.open-next/worker.js')
    return next.fetch(request, env, ctx)
  },
}

export default worker
