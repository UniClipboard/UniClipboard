import { isMarkdownPreferred } from 'fumadocs-core/negotiation'
import pages from './.open-next/pages.json'

// Static assets were checked first. Keep uncommon redirects and router-specific
// responses in OpenNext. Only redirect paths backed by the docs manifest.
async function unmatchedPath(request, assets, url) {
  const path = url.pathname
  if (
    path.includes('%') ||
    path.includes('//') ||
    path === '/_next/image' ||
    request.headers.has('rsc') ||
    request.headers.has('next-action')
  ) {
    return
  }

  // The chat route only implements POST. OPTIONS still goes to Next.js.
  if (path === '/api/chat') {
    return new Response(null, { status: 405, headers: { Allow: 'OPTIONS, POST' } })
  }

  const canonical = path.endsWith('/') ? path.slice(0, -1) : path
  const english = /^\/en(?:\/|$)/.test(canonical)
  const target = english ? canonical.slice(3) || '/' : canonical
  if (path !== canonical || english) {
    if (!pages[target] || isMarkdownPreferred(request)) return
    // Next.js removes the trailing slash before Fumadocs removes /en.
    if (path !== canonical) {
      return new Response(null, { status: 308, headers: { Location: canonical + url.search } })
    }
    return new Response(null, {
      status: 307,
      headers: { Location: target + url.search, 'Set-Cookie': 'FD_LOCALE=en; Path=/' },
    })
  }

  const asset = await assets.fetch(new URL('/_next/docs/404.html.txt', url), {
    method: request.method,
  })
  if (!asset.ok) return
  return new Response(asset.body, {
    status: 404,
    headers: { 'Content-Type': 'text/html; charset=utf-8', 'Cache-Control': 'no-store' },
  })
}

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
  if (!page) return unmatchedPath(request, assets, url)

  const { headers } = request
  const rsc = headers.get('rsc') === '1'
  const segment = headers.get('next-router-segment-prefetch')
  if (headers.has('next-action') || headers.has('range')) return
  if (segment && !rsc) return

  // These prerendered docs depend only on the path. Keep the browser URL
  // intact and use the same query-free asset for HTML, Flight and Markdown.
  const hasQuery = url.search !== ''
  url.search = ''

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
    // Segment prefetch reads the rendered query from this header. Match
    // the empty rendered query embedded in the full static Flight response.
    if (rsc && hasQuery) responseHeaders.set('x-nextjs-rewritten-query', '')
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
